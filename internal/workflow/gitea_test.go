package workflow

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGiteaPackageSource(t *testing.T) {
	const source = "private_owner/package"
	const path = "/api/v1/repos/" + source
	const token = "test-private-credential"
	sha := strings.Repeat("a", 40)
	data := gitArchive(t, map[string]string{"comment": sha})
	unsafeArchive := archive(t, archiveFile{"root/../escape", "unsafe", tar.TypeReg, 0644})
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("followed a source redirect")
	}))
	defer redirect.Close()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("source request used %s", r.Method)
		}
		if r.Header.Get("Authorization") != "token "+token {
			http.Error(w, token, http.StatusUnauthorized)
			return
		}
		switch r.URL.EscapedPath() {
		case path:
			_ = json.NewEncoder(w).Encode(remoteRepo{Private: true, DefaultBranch: "release/main"})
		case path + "/git/commits/refs%2Fheads%2Frelease%2Fmain",
			path + "/git/commits/tags%2Fv1", path + "/git/commits/" + sha[:8]:
			_ = json.NewEncoder(w).Encode(map[string]string{"sha": sha})
		case path + "/git/commits/invalid-sha":
			_ = json.NewEncoder(w).Encode(map[string]string{"sha": sha[:8]})
		case path + "/archive/" + sha + ".tar.gz":
			_, _ = w.Write(data)
		case path + "/archive/" + strings.Repeat("b", 40) + ".tar.gz":
			_, _ = w.Write(unsafeArchive)
		case path + "/archive/" + strings.Repeat("c", 40) + ".tar.gz":
			http.Redirect(w, r, redirect.URL, http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	ctx := t.Context()
	g := &gitea{URL: server.URL, token: token}
	for _, ref := range []string{"", "tags/v1", sha[:8]} {
		revision, err := g.resolveRevision(ctx, source, ref)
		if err != nil || revision != sha {
			t.Fatalf("resolve %q: %q, %v", ref, revision, err)
		}
		dest := t.TempDir()
		if err := g.downloadPackage(ctx, source, revision, dest); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(filepath.Join(dest, ".lumiqo", "workflow.yaml")); err != nil || string(data) != "version: 1\nname: demo\n" {
			t.Fatalf("manifest: %q, %v", data, err)
		}
	}
	for ref, want := range map[string]string{"missing": "resource not found", "invalid-sha": "invalid commit SHA", "..": "invalid Gitea revision"} {
		if _, err := g.resolveRevision(ctx, source, ref); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("resolve %q: %v, want %q", ref, err, want)
		}
	}
	for revision, want := range map[string]string{
		"release/main":          "requires a full commit SHA",
		strings.Repeat("b", 40): "invalid or repeated archive entry",
		strings.Repeat("c", 40): "HTTP 302",
	} {
		if err := g.downloadPackage(ctx, source, revision, t.TempDir()); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("archive %q: %v, want %q", revision, err, want)
		}
	}
	g.token = "unauthorized"
	if err := g.downloadPackage(ctx, source, sha, t.TempDir()); err == nil ||
		!strings.Contains(err.Error(), "HTTP 401") || strings.Contains(err.Error(), token) || strings.Contains(err.Error(), g.token) {
		t.Fatalf("unexpected auth error: %v", err)
	}
}

func TestArchiveRejectsGlobalPathOverride(t *testing.T) {
	data := gitArchive(t, map[string]string{"path": "../escape"})
	if err := extractPackage(bytes.NewReader(data), t.TempDir()); err == nil {
		t.Fatal("accepted global path override")
	}
}

func gitArchive(t *testing.T, pax map[string]string) []byte {
	t.Helper()
	var result bytes.Buffer
	gz := gzip.NewWriter(&result)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{
		Name: "pax_global_header", Typeflag: tar.TypeXGlobalHeader, PAXRecords: pax,
	}); err != nil {
		t.Fatal(err)
	}
	const manifest = "version: 1\nname: demo\n"
	if err := tw.WriteHeader(&tar.Header{
		Name: "root/.lumiqo/workflow.yaml", Typeflag: tar.TypeReg, Size: int64(len(manifest)), Mode: 0644,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(manifest)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return result.Bytes()
}
