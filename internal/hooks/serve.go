package hooks

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

const (
	streamName     = "LUMIQO_EVENTS"
	consumerPrefix = "HOOK_"
	metadataRoot   = "lumiqot-hooks-root"
	metadataHook   = "lumiqot-hook"
	ackWait        = 30 * time.Second
)

// Server gives each hook its own durable consumer, so a slow or failing hook
// delays only itself.
type Server struct {
	Root string
	// Connection returns the broker URL and token. It is called for every
	// connection, so credentials provisioned later are picked up.
	Connection func() (url, token string, err error)
	// Status receives a short connection summary when it changes.
	Status func(string)

	Timeout     time.Duration   // limit for one execution
	Grace       time.Duration   // SIGTERM to SIGKILL
	Rescan      time.Duration   // hooks.d polling interval
	ForgetAfter time.Duration   // how long a hook can be missing before its position is dropped
	Reconnect   time.Duration   // delay after a failed session
	Backoff     []time.Duration // delays between attempts; the event is dropped after the last one
}

func NewServer(root string, connection func() (string, string, error)) *Server {
	return &Server{
		Root: root, Connection: connection, Status: func(string) {},
		Timeout: 10 * time.Minute, Grace: 10 * time.Second,
		Rescan: 5 * time.Second, ForgetAfter: time.Minute, Reconnect: 10 * time.Second,
		Backoff: []time.Duration{10 * time.Second, time.Minute, 5 * time.Minute, 15 * time.Minute},
	}
}

// Run serves until ctx is cancelled. A missing broker is retried.
func (s *Server) Run(ctx context.Context) {
	last := ""
	for ctx.Err() == nil {
		err := s.session(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil && err.Error() != last {
			last = err.Error()
			log.Printf("waiting for events: %v", err)
			s.Status("Waiting for events: " + strings.ReplaceAll(last, "\n", " "))
		}
		sleep(ctx, s.Reconnect)
	}
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

func consumerName(root, id string) string {
	return fmt.Sprintf("%s%x", consumerPrefix, sha256.Sum256([]byte(root+"\x00"+id)))
}

type worker struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func (s *Server) session(ctx context.Context) error {
	url, token, err := s.Connection()
	if err != nil {
		return err
	}
	closed := make(chan struct{})
	nc, err := nats.Connect(url, nats.Name("lumiqot-hooks"), nats.Token(token), nats.Timeout(2*time.Second),
		nats.MaxReconnects(-1),
		nats.ClosedHandler(func(*nats.Conn) { close(closed) }),
		nats.ErrorHandler(func(*nats.Conn, *nats.Subscription, error) {}),
		nats.DisconnectErrHandler(func(*nats.Conn, error) { s.Status("NATS disconnected") }),
		nats.ReconnectHandler(func(*nats.Conn) { s.Status("Connected to NATS") }))
	if err != nil {
		return fmt.Errorf("NATS connection failed: %w", err)
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		return err
	}
	setup, cancelSetup := context.WithTimeout(ctx, 15*time.Second)
	defer cancelSetup()
	stream, err := js.Stream(setup, streamName)
	if err != nil {
		return fmt.Errorf("stream %s: %w", streamName, err)
	}
	// Consumers from an earlier run whose hooks are gone must be dropped too.
	missing := map[string]time.Time{}
	known := stream.ListConsumers(setup)
	for info := range known.Info() {
		if info.Config.Metadata[metadataRoot] == s.Root && info.Config.Metadata[metadataHook] != "" {
			missing[info.Config.Metadata[metadataHook]] = time.Now()
		}
	}
	if err := known.Err(); err != nil {
		return fmt.Errorf("list consumers: %w", err)
	}

	log.Printf("connected to NATS; hooks directory %s", s.Root)
	s.Status("Connected to NATS")
	ctx, cancel := context.WithCancel(ctx)
	workers := map[string]worker{}
	defer func() {
		cancel()
		for _, w := range workers {
			<-w.done
		}
		// Deliver the final acknowledgements before closing the connection.
		nc.FlushTimeout(2 * time.Second)
	}()
	scanError := ""
	for {
		all, err := Scan(s.Root)
		if err != nil {
			// Keep running hooks and positions while the directory is unreadable.
			if err.Error() != scanError {
				log.Printf("scan hooks: %v", err)
			}
			scanError = err.Error()
		} else {
			scanError = ""
			s.reconcile(ctx, js, all, workers, missing)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-closed:
			return errors.New("NATS connection closed")
		case <-time.After(s.Rescan):
		}
	}
}

func (s *Server) reconcile(ctx context.Context, js jetstream.JetStream, all []Hook, workers map[string]worker, missing map[string]time.Time) {
	ready := map[string]bool{}
	for _, h := range all {
		if h.State != StateReady {
			continue
		}
		id := h.ID()
		ready[id] = true
		delete(missing, id)
		if w, ok := workers[id]; ok {
			// A worker ends only after its hook went missing. Start a new
			// one if the hook came back in the meantime.
			select {
			case <-w.done:
			default:
				continue
			}
		}
		hookCtx, cancel := context.WithCancel(ctx)
		w := worker{cancel, make(chan struct{})}
		workers[id] = w
		log.Printf("%s: watching %s", id, h.Subject())
		go func() {
			defer close(w.done)
			s.consume(hookCtx, ctx, js, h)
		}()
	}
	for id, w := range workers {
		if ready[id] {
			continue
		}
		if _, ok := missing[id]; !ok {
			// Let a running execution finish, then stop.
			w.cancel()
			missing[id] = time.Now()
		}
		select {
		case <-w.done:
			delete(workers, id)
			log.Printf("%s: stopped", id)
		default:
		}
	}
	// Replacing a file briefly removes it, so keep the position for a while.
	for id, since := range missing {
		if _, running := workers[id]; running || time.Since(since) < s.ForgetAfter {
			continue
		}
		request, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := js.DeleteConsumer(request, streamName, consumerName(s.Root, id))
		cancel()
		if err == nil || errors.Is(err, jetstream.ErrConsumerNotFound) {
			delete(missing, id)
			log.Printf("%s: removed", id)
		}
	}
}

// consume fetches until fetchCtx is cancelled. Executions are bound to runCtx.
func (s *Server) consume(fetchCtx, runCtx context.Context, js jetstream.JetStream, h Hook) {
	last := ""
	for fetchCtx.Err() == nil {
		err := s.fetch(fetchCtx, runCtx, js, h)
		if fetchCtx.Err() != nil {
			return
		}
		if err != nil && err.Error() != last {
			last = err.Error()
			log.Printf("%s: %v", h.ID(), err)
		}
		sleep(fetchCtx, s.Rescan)
	}
}

func (s *Server) fetch(fetchCtx, runCtx context.Context, js jetstream.JetStream, h Hook) error {
	setup, cancel := context.WithTimeout(fetchCtx, 5*time.Second)
	defer cancel()
	consumer, err := js.CreateOrUpdateConsumer(setup, streamName, jetstream.ConsumerConfig{
		Durable:       consumerName(s.Root, h.ID()),
		Description:   "lumiqot hook " + h.ID(),
		Metadata:      map[string]string{metadataRoot: s.Root, metadataHook: h.ID()},
		FilterSubject: h.Subject(),
		// A new hook must not replay the retained history.
		DeliverPolicy: jetstream.DeliverNewPolicy,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       ackWait,
	})
	if err != nil {
		return fmt.Errorf("create consumer: %w", err)
	}
	for fetchCtx.Err() == nil {
		pull, done := context.WithTimeout(fetchCtx, 30*time.Second)
		msg, err := consumer.Next(jetstream.FetchContext(pull))
		done()
		if errors.Is(err, nats.ErrTimeout) || errors.Is(err, context.DeadlineExceeded) {
			continue
		}
		if err != nil {
			return fmt.Errorf("fetch event: %w", err)
		}
		s.handle(runCtx, h, msg)
	}
	return nil
}

func (s *Server) handle(ctx context.Context, h Hook, msg jetstream.Msg) {
	meta, err := msg.Metadata()
	if err != nil {
		log.Printf("%s: %v", h.ID(), err)
		return
	}
	attempt, limit := meta.NumDelivered, uint64(len(s.Backoff)+1)
	label := fmt.Sprintf("%s: event %d attempt %d/%d", h.ID(), meta.Sequence.Stream, attempt, limit)
	if attempt > limit {
		// Earlier attempts ended without an answer, such as after a crash.
		log.Printf("%s: dropped", label)
		msg.Term()
		return
	}
	run, cancel := context.WithTimeout(ctx, s.Timeout)
	defer cancel()
	var keepalive sync.WaitGroup
	keepalive.Add(1)
	go func() {
		defer keepalive.Done()
		tick := time.NewTicker(ackWait / 3)
		defer tick.Stop()
		for {
			select {
			case <-run.Done():
				return
			case <-tick.C:
				msg.InProgress()
			}
		}
	}()
	started := time.Now()
	out := &lineLogger{prefix: h.ID() + ": "}
	err = Exec(run, h, msg.Data(), attempt, s.Grace, out, out)
	out.flush()
	cancel()
	keepalive.Wait()
	elapsed := time.Since(started).Round(time.Millisecond)
	switch {
	case err == nil:
		log.Printf("%s: ok in %s", label, elapsed)
		// Confirm the acknowledgement so that a lost one is visible.
		confirm, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer done()
		if err := msg.DoubleAck(confirm); err != nil {
			log.Printf("%s: acknowledge: %v", label, err)
		}
	case ctx.Err() != nil:
		log.Printf("%s: interrupted by shutdown", label)
		msg.Nak()
	case attempt == limit:
		log.Printf("%s: failed after %s: %v; giving up", label, elapsed, err)
		msg.Term()
	default:
		delay := s.Backoff[attempt-1]
		log.Printf("%s: failed after %s: %v; retrying in %s", label, elapsed, err, delay)
		msg.NakWithDelay(delay)
	}
}

// LastEvent returns the newest retained event for a hook.
func LastEvent(ctx context.Context, url, token string, h Hook) ([]byte, error) {
	nc, err := nats.Connect(url, nats.Token(token), nats.Timeout(2*time.Second))
	if err != nil {
		return nil, fmt.Errorf("NATS connection failed: %w", err)
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		return nil, err
	}
	stream, err := js.Stream(ctx, streamName)
	if err != nil {
		return nil, fmt.Errorf("stream %s: %w", streamName, err)
	}
	msg, err := stream.GetLastMsgForSubject(ctx, h.Subject())
	if err != nil {
		return nil, fmt.Errorf("last %s event: %w", h.Subject(), err)
	}
	return msg.Data, nil
}

// lineLogger prefixes hook output. os/exec serializes writes when stdout and
// stderr share one writer.
type lineLogger struct {
	prefix string
	buf    []byte
}

const maxLogLine = 8 << 10

func (l *lineLogger) Write(p []byte) (int, error) {
	l.buf = append(l.buf, p...)
	for {
		i := bytes.IndexByte(l.buf, '\n')
		if i < 0 {
			if len(l.buf) < maxLogLine {
				return len(p), nil
			}
			i = maxLogLine
			log.Print(l.prefix, string(l.buf[:i]))
			l.buf = l.buf[i:]
			continue
		}
		log.Print(l.prefix, string(l.buf[:i]))
		l.buf = l.buf[i+1:]
	}
}

func (l *lineLogger) flush() {
	if len(l.buf) > 0 {
		log.Print(l.prefix, string(l.buf))
		l.buf = nil
	}
}
