package main

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestHelperTimeout(t *testing.T) {
	for _, mode := range []string{"", "--offer-actions", "--observe"} {
		if got := helperTimeout(mode); got != 15*time.Second {
			t.Errorf("observation %q: timeout %s", mode, got)
		}
	}
	for _, mode := range []string{"--press", "--scroll", "--set-text", "--list-windows", "--unknown"} {
		if got := helperTimeout(mode); got != 10*time.Second {
			t.Errorf("command %q: timeout %s", mode, got)
		}
	}
}

func TestTimedOutPressCannotBeReplayed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		state := &observations{gate: make(chan struct{}, 1), check: stableSession}
		session := new(mcp.ServerSession)
		ref := rememberLifecycleButton(t, state, session)
		calls := 0
		dispatch := func(ctx context.Context, mode string, _ []byte) ([]byte, error) {
			calls++
			ctx, cancel := context.WithTimeout(ctx, helperTimeout(mode))
			defer cancel()
			<-ctx.Done()
			return nil, ctx.Err()
		}
		run := func() error {
			_, _, err := state.runAction(t.Context(), dispatch, session, ref, actionPress, actionPayload{})
			return err
		}
		start := time.Now()
		if err := run(); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 10*time.Second {
			t.Fatalf("unexpected action deadline: %v after %v", err, time.Since(start))
		}
		if err := run(); err == nil || calls != 1 {
			t.Fatalf("ambiguous action replay: %v, calls=%d", err, calls)
		}
	})
}

func TestUnknownPressRequiresObservationWithoutRetry(t *testing.T) {
	var calls atomic.Int32
	state, server, client := connectActionLifecycle(t, func(_ context.Context, _ string, _ []byte) ([]byte, error) {
		calls.Add(1)
		return []byte(`{"outcome":"unknown","next_tool":"makc_press"}`), nil
	})
	ref := rememberLifecycleButton(t, state, server)
	r, err := client.CallTool(t.Context(), pressArgs(ref))
	if err != nil || r.IsError {
		t.Fatalf("ambiguous receipt: %+v (%v)", r, err)
	}
	var receipt actionReceipt
	parseResult(t, r, &receipt)
	if receipt.Outcome != "unknown" || receipt.NextTool != "makc_observe" {
		t.Fatalf("ambiguous receipt: %+v", receipt)
	}
	duplicate, err := client.CallTool(t.Context(), pressArgs(ref))
	if err != nil {
		t.Fatal(err)
	}
	expectStale(t, duplicate)
	if calls.Load() != 1 {
		t.Fatalf("ambiguous press was dispatched %d times", calls.Load())
	}
}

func TestQueuedDesktopActionKeepsRefWhenCanceled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dispatched := 0
		state, server, client := connectActionLifecycle(t, func(_ context.Context, _ string, _ []byte) ([]byte, error) {
			dispatched++
			return []byte(`{"outcome":"accepted"}`), nil
		})
		ref := rememberLifecycleButton(t, state, server)
		unlock, err := state.acquire(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		// Hold the gate as an in-progress observation would.
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		result := make(chan error, 1)
		go func() {
			_, err := client.CallTool(ctx, pressArgs(ref))
			result <- err
		}()
		synctest.Wait()
		select {
		case err := <-result:
			unlock()
			t.Fatalf("the queued press finished before cancellation: %v", err)
		default:
		}
		cancel()
		synctest.Wait()
		select {
		case err = <-result:
		default:
			unlock()
			t.Fatal("cancellation did not finish the queued request")
		}
		unlock()
		if !errors.Is(err, context.Canceled) || dispatched != 0 {
			t.Fatalf("queued cancellation: error=%v dispatched=%d", err, dispatched)
		}
		requireAcceptedLifecyclePress(t, client, ref)
		if dispatched != 1 {
			t.Fatalf("the unchanged ref should dispatch once, got %d calls", dispatched)
		}
	})
}

func TestDispatchedDesktopActionRequiresFreshObservationOnCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dispatched := 0
		reachedNative := make(chan struct{})
		nativeCanceled := make(chan error, 1)
		state, server, client := connectActionLifecycle(t, func(ctx context.Context, _ string, _ []byte) ([]byte, error) {
			dispatched++
			if dispatched > 1 {
				return []byte(`{"outcome":"accepted"}`), nil
			}
			close(reachedNative)
			<-ctx.Done()
			nativeCanceled <- ctx.Err()
			return nil, ctx.Err()
		})
		ref := rememberLifecycleButton(t, state, server)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		first := make(chan error, 1)
		go func() {
			_, err := client.CallTool(ctx, pressArgs(ref))
			first <- err
		}()
		synctest.Wait()
		select {
		case <-reachedNative:
		default:
			t.Fatal("the test press did not reach the native dispatcher")
		}

		type callResult struct {
			reply *mcp.CallToolResult
			err   error
		}
		duplicate := make(chan callResult, 1)
		go func() {
			r, err := client.CallTool(context.Background(), pressArgs(ref))
			duplicate <- callResult{r, err}
		}()
		synctest.Wait()
		select {
		case <-duplicate:
			t.Fatal("a second press completed while the native dispatcher was busy")
		default:
		}
		cancel()
		synctest.Wait()
		select {
		case err := <-first:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("client cancellation: %v", err)
			}
		default:
			t.Fatal("cancellation did not finish the dispatched request")
		}
		select {
		case err := <-nativeCanceled:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("native cancellation: %v", err)
			}
		default:
			t.Fatal("client cancellation did not reach the native dispatcher")
		}
		select {
		case result := <-duplicate:
			if result.err != nil || result.reply == nil {
				t.Fatalf("queued duplicate did not receive an MCP result: %v", result.err)
			}
			expectStale(t, result.reply)
		default:
			t.Fatal("canceled native dispatch did not release the gate")
		}
		if dispatched != 1 {
			t.Fatalf("concurrent reuse dispatched %d times", dispatched)
		}
		requireAcceptedLifecyclePress(t, client, rememberLifecycleButton(t, state, server))
		if dispatched != 2 {
			t.Fatalf("fresh observation did not allow the next request: %d dispatches", dispatched)
		}
	})
}

func connectActionLifecycle(t *testing.T, dispatch actionDispatch) (*observations, *mcp.ServerSession, *mcp.ClientSession) {
	t.Helper()
	state := &observations{gate: make(chan struct{}, 1), check: stableSession}
	server := mcp.NewServer(&mcp.Implementation{Name: "desktop-action-lifecycle", Version: "1"}, nil)
	addPressTool(server, dispatch, state)
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "desktop-action-client", Version: "1"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return state, ss, cs
}

func rememberLifecycleButton(t *testing.T, state *observations, server *mcp.ServerSession) actionRef {
	t.Helper()
	unlock, err := state.acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	enabled := true
	button := node{Role: "AXButton", Label: "Fixture", Enabled: &enabled}
	o := observation{
		metadata:    metadata{WindowID: 1, StartedAt: 2, Focused: true, Tree: tree{Nodes: []node{button}}},
		NativeTree:  nativeTree{Nodes: []nativeNode{{node: button, ElementID: "button"}}},
		Fingerprint: "fixture-fingerprint",
	}
	o.NativeTree.Nodes[0].Action = actionPress
	state.remember(server, &o, time.Now().Add(snapshotTTL), actionOptions{press: true})
	return findRef(o.metadata, "Fixture", actionPress)
}

func pressArgs(ref actionRef) *mcp.CallToolParams {
	return &mcp.CallToolParams{Name: "makc_press", Arguments: ref}
}

func requireAcceptedLifecyclePress(t *testing.T, client *mcp.ClientSession, ref actionRef) {
	t.Helper()
	r, err := client.CallTool(context.Background(), pressArgs(ref))
	if err != nil || r.IsError {
		t.Fatalf("press rejected: %+v (%v)", r, err)
	}
	var receipt actionReceipt
	parseResult(t, r, &receipt)
	if receipt.Outcome != "accepted" || receipt.NextTool != "makc_observe" {
		t.Fatalf("press outcome: %+v", receipt)
	}
}
