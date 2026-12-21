package main

import (
	"strings"
	"testing"
)

func TestResolveBreak(t *testing.T) {
	tests := []struct {
		in      string
		want    string
		wantErr string
	}{
		{in: "cheap/file_swap", want: "breaks/cheap/file_swap/file_swap.go"},
		{in: "breaks/cheap/file_swap/", want: "breaks/cheap/file_swap/file_swap.go"},
		{in: "cheap/file_swap/file_swap.go", want: "breaks/cheap/file_swap/file_swap.go"},
		{in: "expensive/time", want: "breaks/expensive/time/time.go"},
		{in: "file_swap", wantErr: "invalid break"},
		{in: "cheap/../../etc", wantErr: "invalid break"},
		{in: "medium/file_swap", wantErr: "invalid break"},
		{in: "cheap/does_not_exist", wantErr: "expected exactly one .go file"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := resolveBreak(tt.in)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("resolveBreak(%q) error = %v, want containing %q", tt.in, err, tt.wantErr)
				}
				if !strings.Contains(err.Error(), "cheap/file_swap") {
					t.Errorf("error should list available breaks, got: %v", err)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("resolveBreak(%q) = %q, %v; want %q", tt.in, got, err, tt.want)
			}
		})
	}
}
