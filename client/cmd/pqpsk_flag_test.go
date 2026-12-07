package cmd

import (
	"testing"

	"github.com/spf13/cobra"
)

func pqTestCommand(t *testing.T) *cobra.Command {
	t.Helper()
	cmd := &cobra.Command{}
	cmd.Flags().StringVar(&pqPSKMode, pqPSKModeFlag, pqPSKModeDefault(), "")
	return cmd
}

func TestSetPQPSKModeField(t *testing.T) {
	t.Run("neither flag nor env carries nothing", func(t *testing.T) {
		t.Setenv(envPQPSKMode, "")
		cmd := pqTestCommand(t)
		assigned := ""
		if !setPQPSKModeField(cmd, func(mode string) { assigned = mode }) {
			t.Fatal("valid default must not abort")
		}
		if assigned != "" {
			t.Fatalf("nothing set, yet %q was assigned", assigned)
		}
	})

	t.Run("env carries the mode without an explicit flag", func(t *testing.T) {
		t.Setenv(envPQPSKMode, "require")
		cmd := pqTestCommand(t)
		assigned := ""
		if !setPQPSKModeField(cmd, func(mode string) { assigned = mode }) {
			t.Fatal("valid env mode must not abort")
		}
		if assigned != "require" {
			t.Fatalf("env mode require not carried, got %q", assigned)
		}
	})

	t.Run("explicit flag carries the mode", func(t *testing.T) {
		t.Setenv(envPQPSKMode, "")
		cmd := pqTestCommand(t)
		if err := cmd.Flags().Set(pqPSKModeFlag, "auto"); err != nil {
			t.Fatal(err)
		}
		assigned := ""
		if !setPQPSKModeField(cmd, func(mode string) { assigned = mode }) {
			t.Fatal("valid flag mode must not abort")
		}
		if assigned != "auto" {
			t.Fatalf("flag mode auto not carried, got %q", assigned)
		}
	})

	t.Run("invalid value aborts", func(t *testing.T) {
		t.Setenv(envPQPSKMode, "")
		cmd := pqTestCommand(t)
		if err := cmd.Flags().Set(pqPSKModeFlag, "bogus"); err != nil {
			t.Fatal(err)
		}
		if setPQPSKModeField(cmd, func(mode string) {}) {
			t.Fatal("invalid mode must abort")
		}
	})
}
