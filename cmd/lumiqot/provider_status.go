package main

import (
	"fmt"
	"io"
	"maps"
	"slices"
)

type providerStatus struct {
	State    string   `json:"state"`
	Reason   string   `json:"reason,omitempty"`
	Waiting  *int     `json:"waiting_jobs,omitempty"`
	Minimum  *float64 `json:"min_remaining_percent,omitempty"`
	RetryAt  string   `json:"retry_at,omitempty"`
	ResumeAt string   `json:"resume_at,omitempty"`
	Reading  *struct {
		ObservedAt string `json:"observed_at"`
		Allowed    *bool  `json:"ordinary_usage_allowed,omitempty"`
		Windows    []struct {
			Name      string  `json:"name"`
			Minutes   *int    `json:"window_minutes,omitempty"`
			Remaining float64 `json:"remaining_percent"`
			Reset     string  `json:"resets_at,omitempty"`
		} `json:"windows"`
	} `json:"quota,omitempty"`
}

func printProviders(w io.Writer, providers map[string]providerStatus) {
	for _, name := range slices.Sorted(maps.Keys(providers)) {
		p := providers[name]
		fmt.Fprintf(w, "  %s: %s", name, p.State)
		if p.Waiting != nil {
			fmt.Fprintf(w, " waiting_jobs=%d", *p.Waiting)
		}
		if p.Minimum != nil {
			fmt.Fprintf(w, " min_remaining=%g%%", *p.Minimum)
		}
		if p.Reading != nil {
			for _, window := range p.Reading.Windows {
				label := window.Name
				if window.Minutes != nil {
					label = fmt.Sprintf("%dm", *window.Minutes)
				}
				fmt.Fprintf(w, " %s=%.1f%%", label, window.Remaining)
			}
			fmt.Fprintf(w, " observed_at=%s", p.Reading.ObservedAt)
		}
		if p.ResumeAt != "" {
			fmt.Fprintf(w, " resume_at=%s", p.ResumeAt)
		}
		if p.RetryAt != "" {
			fmt.Fprintf(w, " retry_at=%s", p.RetryAt)
		}
		if p.Reason != "" {
			fmt.Fprintf(w, " reason=%s", p.Reason)
		}
		fmt.Fprintln(w)
	}
}
