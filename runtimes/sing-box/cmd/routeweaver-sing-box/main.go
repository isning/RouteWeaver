//go:debug multipathtcp=0

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/option"
	sjson "github.com/sagernet/sing/common/json"

	"routeweaver/internal/entrypolicy"
	"routeweaver/internal/privateipc"
	managed "routeweaver/runtimes/sing-box"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "managed sing-box:", err)
		os.Exit(1)
	}
}

func run(args []string) (result error) {
	// Disable MPTCP before the core opens any sockets or listeners.
	debug := make([]string, 0)
	for _, setting := range strings.Split(os.Getenv("GODEBUG"), ",") {
		if setting != "" && !strings.HasPrefix(setting, "multipathtcp=") {
			debug = append(debug, setting)
		}
	}
	debug = append(debug, "multipathtcp=0")
	if err := os.Setenv("GODEBUG", strings.Join(debug, ",")); err != nil {
		return errors.New("cannot disable unsupported MPTCP")
	}

	if len(args) == 1 && args[0] == "version" {
		fmt.Println("RouteWeaver managed-sing-box", managed.Version, "sing-box", managed.CoreVersion)
		return nil
	}
	if len(args) < 1 || (args[0] != "check" && args[0] != "run") {
		return errors.New("expected version, check or run")
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	config := fs.String("config", "", "native JSON path")
	policy := fs.String("policy", "", "policy sidecar path")
	admission := fs.String("admission-socket", "", "private agent socket")
	control := fs.String("control-socket", "", "private runtime socket")
	ipc := fs.String("ipc", "", "private IPC transport: pipes or unix")
	journalPath := fs.String("journal-dir", "", "private persistent counter journal")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 || *config == "" || *policy == "" {
		return errors.New("explicit config and policy paths required")
	}
	native, err := os.ReadFile(*config)
	if err != nil {
		return errors.New("native config unreadable")
	}
	p, err := os.Open(*policy)
	if err != nil {
		return errors.New("policy unreadable")
	}
	d, err := managed.DecodeDescriptor(p)
	_ = p.Close()
	if err != nil {
		return err
	}
	if err = managed.Validate(native, d); err != nil {
		return fmt.Errorf("native config or managed policy rejected: %w", err)
	}
	if args[0] == "check" {
		// Also validate natively through sing-box option parser + box.New without starting.
		ctx := include.Context(context.Background())
		sbOpts, err := sjson.UnmarshalExtendedContext[option.Options](ctx, native)
		if err != nil {
			return fmt.Errorf("native sing-box decode failed: %w", err)
		}
		instance, err := box.New(box.Options{Options: sbOpts, Context: ctx})
		if err != nil {
			return fmt.Errorf("native sing-box construction failed: %w", err)
		}
		_ = instance.Close()
		return nil
	}
	if *journalPath == "" {
		return errors.New("persistent journal path required")
	}

	var broker entrypolicy.Admission
	var brokerDone <-chan struct{}
	var controlDone <-chan struct{}
	var controlPipes *privateipc.Duplex
	if *ipc == "pipes" {
		reader, writer := os.NewFile(3, "admission-response"), os.NewFile(4, "admission-request")
		if reader == nil || writer == nil {
			return errors.New("missing inherited admission descriptors")
		}
		client := privateipc.NewAdmissionClient(privateipc.NewDuplex(reader, writer))
		defer client.Close()
		broker = client
		brokerDone = client.Done()

		controlReader, controlWriter := os.NewFile(5, "control-request"), os.NewFile(6, "control-response")
		if controlReader == nil || controlWriter == nil {
			return errors.New("missing inherited control descriptors")
		}
		controlPipes = privateipc.NewDuplex(controlReader, controlWriter)
		controlDone = controlPipes.Done()
		defer controlPipes.Close()
	} else if *ipc == "unix" {
		if *admission == "" || *control == "" {
			return errors.New("explicit private Unix socket paths required")
		}
		client, err := managed.NewSocketAdmission(*admission)
		if err != nil {
			return err
		}
		defer client.Close()
		broker = client
	} else {
		return errors.New("explicit private IPC transport required")
	}

	r, err := managed.New(native, d, broker)
	if err != nil {
		return fmt.Errorf("runtime construction failed: %w", err)
	}
	journal, err := managed.BeginJournal(*journalPath, r.Snapshot())
	if err != nil {
		_ = r.Close()
		return err
	}

	var closeControl func() error
	defer func() {
		if closeControl != nil {
			defer closeControl()
		}
		result = finishRuntime(r, journal, result)
	}()
	if controlPipes != nil {
		go privateipc.ServeControl(controlPipes, r)
	} else {
		closeControl, err = r.ServeControl(*control)
		if err != nil {
			return err
		}
	}
	if err = r.Start(); err != nil {
		return fmt.Errorf("runtime start failed: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	select {
	case <-ctx.Done():
	case <-brokerDone:
	case <-controlDone:
	}
	return nil
}

type drainingRuntime interface {
	Close() error
	Snapshot() entrypolicy.Snapshot
}

func finishRuntime(r drainingRuntime, journal *managed.Journal, cause error) error {
	if err := r.Close(); err != nil {
		return errors.Join(cause, fmt.Errorf("runtime close failed; epoch requires reconciliation: %w", err))
	}
	if err := journal.Finish(r.Snapshot()); err != nil {
		return errors.Join(cause, fmt.Errorf("runtime finalization failed; epoch requires reconciliation: %w", err))
	}
	return cause
}
