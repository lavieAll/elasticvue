package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/lavieAll/elasticvue/cli/internal/capabilities"
	"github.com/lavieAll/elasticvue/cli/internal/es"
)

func testApp() *App {
	app := NewApp()
	app.out = &bytes.Buffer{}
	app.errOut = &bytes.Buffer{}
	app.in = strings.NewReader("no\n")
	app.isTTY = false
	return app
}

func TestConfirmRequiresYesInNonInteractiveMode(t *testing.T) {
	app := testApp()
	err := app.confirm("delete index")
	if err == nil {
		t.Fatal("expected confirmation error")
	}
	if es.ExitCode(err) != es.ExitNeedConfirm {
		t.Fatalf("expected exit code %d, got %d", es.ExitNeedConfirm, es.ExitCode(err))
	}
}

func TestConfirmSkipsWithYesFlag(t *testing.T) {
	app := testApp()
	app.yes = true
	if err := app.confirm("delete index"); err != nil {
		t.Fatalf("--yes must skip the prompt: %v", err)
	}
}

func TestConfirmInteractiveRejectsUnexpectedInput(t *testing.T) {
	app := testApp()
	app.isTTY = true
	if err := app.confirm("delete index"); err == nil {
		t.Fatal("unexpected input must cancel the operation")
	}
}

func TestConfirmInteractiveAcceptsYes(t *testing.T) {
	app := testApp()
	app.isTTY = true
	app.in = strings.NewReader("yes\n")
	if err := app.confirm("delete index"); err != nil {
		t.Fatalf("yes must be accepted: %v", err)
	}
}

func TestGuardDestructivePattern(t *testing.T) {
	app := testApp()
	caps := capabilities.Capabilities{DestructiveRequiresNameDefault: true}
	if err := app.guardDestructivePattern("logs-*", caps); err == nil {
		t.Fatal("wildcards must be rejected when destructive_requires_name is enabled")
	}
	if err := app.guardDestructivePattern("_all", caps); err == nil {
		t.Fatal("_all must be rejected when destructive_requires_name is enabled")
	}
	if err := app.guardDestructivePattern("logs", caps); err != nil {
		t.Fatalf("explicit names must be accepted: %v", err)
	}
	caps.DestructiveRequiresNameDefault = false
	if err := app.guardDestructivePattern("logs-*", caps); err != nil {
		t.Fatalf("wildcards must be allowed when the setting is disabled: %v", err)
	}
}

func TestRequireCap(t *testing.T) {
	app := testApp()
	err := app.requireCap(false, "tasks", "elasticsearch >= 2.3")
	if err == nil || es.ExitCode(err) != es.ExitUnsupported {
		t.Fatalf("expected unsupported error, got %v", err)
	}
	if err := app.requireCap(true, "tasks", ""); err != nil {
		t.Fatal(err)
	}
}

func TestRewriteURI(t *testing.T) {
	if actual := rewriteURI("http://192.168.23.30:9200", "127.0.0.1:9999"); actual != "http://127.0.0.1:9999" {
		t.Fatalf("unexpected uri %q", actual)
	}
}
