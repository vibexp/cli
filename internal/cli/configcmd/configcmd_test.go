package configcmd

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vibexp/cli/internal/config"
)

func TestContextOrganization(t *testing.T) {
	store := &config.Store{Path: filepath.Join(t.TempDir(), "config.yaml")}
	if err := store.Save(&config.File{CurrentContext: "dev", Contexts: []config.Context{
		{Name: "dev", BaseURL: "https://a.example.com", Organization: "Acme"},
		{Name: "old", BaseURL: "https://a.example.com"},
	}}); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := New(func() (*config.Store, error) { return store, nil }, func(string) string { return "" })
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("config %v: %v", args, err)
		}
		return out.String()
	}
	shown := func() bool { t.Helper(); return strings.Contains(run("get-contexts"), "Acme") }

	if !strings.Contains(run("get-contexts"), "ORGANIZATION") || !shown() {
		t.Error("get-contexts does not show the organization")
	}
	run("set-context", "dev", "--team", "backend", "--base-url", "https://a.example.com")
	if !shown() {
		t.Error("an unchanged server must keep the organization")
	}
	run("set-context", "dev", "--base-url", "https://b.example.com")
	if shown() {
		t.Error("another server must clear the organization")
	}
}
