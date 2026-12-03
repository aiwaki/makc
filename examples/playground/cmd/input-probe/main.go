// Command input-probe measures cross-process tag attribution in a Windows VM.
package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"time"

	"github.com/aiwaki/makc"
)

const samplesPerSender = 8
const usage = "Usage: input-probe --local-test (interactive Windows VM, no clicks or keys)"

type observation struct {
	Ready          bool    `json:"ready,omitempty"`
	Tag            uintptr `json:"tag,omitempty"`
	Injected       bool    `json:"injected,omitempty"`
	LowerIntegrity bool    `json:"lowerIntegrity,omitempty"`
}

func main() {
	if len(os.Args) == 1 || (len(os.Args) == 2 && os.Args[1] == "--help") {
		fmt.Println(usage)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "input-probe: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if runtime.GOOS != "windows" {
		return errors.New("the live input probe requires an interactive Windows VM")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	switch {
	case len(args) == 1 && args[0] == "--local-test":
		return runProbe(ctx, os.Stdout, os.Stderr)
	case len(args) == 3 && args[0] == "--observer":
		a, errA := strconv.ParseUint(args[1], 10, strconv.IntSize)
		b, errB := strconv.ParseUint(args[2], 10, strconv.IntSize)
		if errA != nil || errB != nil || a == 0 || b == 0 || a == b {
			return errors.New("observer requires two distinct nonzero test tags")
		}
		return observe(ctx, os.Stdout, uintptr(a), uintptr(b))
	default:
		return errors.New(usage)
	}
}

func openClient(ctx context.Context, opts ...makc.Option) (*makc.Client, error) {
	return makc.OpenContext(ctx, append(opts, makc.WithMouseInjection(makc.MouseInjectionSendInput),
		makc.WithKeyboardInjection(makc.KeyboardInjectionSendInput))...)
}

func probeTags() (tags [2]uintptr, err error) {
	// Use a width that survives the Windows/ARM64 hook path observed in the VM.
	for tags[0] == 0 || tags[1] == 0 || tags[0] == tags[1] {
		var data [8]byte
		if _, err := rand.Read(data[:]); err != nil {
			return tags, err
		}
		tags[0] = uintptr(binary.LittleEndian.Uint32(data[:4]) & 0x7fffffff)
		tags[1] = uintptr(binary.LittleEndian.Uint32(data[4:]) & 0x7fffffff)
	}
	return tags, nil
}

func observe(ctx context.Context, output io.Writer, tagA, tagB uintptr) (err error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	client, err := openClient(ctx, makc.WithInputTag(0))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, client.Close()) }()
	listener, err := client.Listen(ctx, makc.ListenOptions{
		Backend: makc.ListenBackendLowLevelHook, Mask: makc.ListenMouse, IncludeInjected: true,
	})
	if err != nil {
		return err
	}
	defer listener.Close()
	encoder := json.NewEncoder(output)
	if err := encoder.Encode(observation{Ready: true}); err != nil {
		return err
	}
	var matched, otherInjected, zeroTags, lowWordMatches int
	for matched < 2*samplesPerSender {
		select {
		case <-ctx.Done():
			return fmt.Errorf("observer stopped after %d matching moves and %d other injected moves "+
				"(%d zero tags, %d matching low 32 bits): %w",
				matched, otherInjected, zeroTags, lowWordMatches, ctx.Err())
		case event, ok := <-listener.Events:
			if !ok {
				if err := listener.Wait(); err != nil {
					return err
				}
				return errors.New("observer stopped before collecting all test events")
			}
			if event.Kind != makc.InputEventMouseMove {
				continue
			}
			if event.ExtraInfo != tagA && event.ExtraInfo != tagB {
				if event.Injected {
					otherInjected++
					if event.ExtraInfo == 0 {
						zeroTags++
					} else if uint32(event.ExtraInfo) == uint32(tagA) ||
						uint32(event.ExtraInfo) == uint32(tagB) {
						lowWordMatches++
					}
				}
				continue
			}
			if err := encoder.Encode(observation{
				Tag: event.ExtraInfo, Injected: event.Injected, LowerIntegrity: event.LowerIntegrityInjected,
			}); err != nil {
				return err
			}
			matched++
		}
	}
	return nil
}

func runProbe(ctx context.Context, output, stderr io.Writer) (err error) {
	tags, err := probeTags()
	if err != nil {
		return err
	}
	clients := make([]*makc.Client, 0, 2)
	defer func() {
		for _, client := range clients {
			err = errors.Join(err, client.Close())
		}
	}()
	for _, tag := range tags {
		client, err := openClient(ctx, makc.WithInputTag(tag))
		if err != nil {
			return err
		}
		clients = append(clients, client)
	}
	origin, err := clients[0].Mouse.Position(ctx)
	if err != nil {
		return err
	}
	screen, err := clients[0].Mouse.ScreenSize(ctx)
	if err != nil {
		return err
	}
	if screen.X < 2 || origin.X < 0 || origin.X >= screen.X || origin.Y < 0 || origin.Y >= screen.Y {
		return errors.New("the probe must start with the pointer on the primary display")
	}
	neighbor := origin
	if origin.X == screen.X-1 {
		neighbor.X--
	} else {
		neighbor.X++
	}
	atNeighbor := false
	defer func() {
		if !atNeighbor {
			return
		}
		restoreCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if point, posErr := clients[0].Mouse.Position(restoreCtx); posErr == nil && point == neighbor {
			err = errors.Join(err, clients[0].Mouse.MoveTo(restoreCtx, origin.X, origin.Y))
		}
	}()
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	child := exec.CommandContext(ctx, binary, "--observer", fmt.Sprint(tags[0]), fmt.Sprint(tags[1]))
	child.Stderr = stderr
	stream, err := child.StdoutPipe()
	if err != nil {
		return err
	}
	if err := child.Start(); err != nil {
		return err
	}
	waited := false
	defer func() {
		if !waited {
			cancel()
			_ = child.Wait()
		}
	}()

	decoder := json.NewDecoder(stream)
	var ready observation
	if err := decoder.Decode(&ready); err != nil {
		return fmt.Errorf("start observer: %w", err)
	}
	if !ready.Ready {
		return errors.New("observer did not confirm readiness")
	}
	report, err := collect(decoder, tags, func(sample, sender int) error {
		expected := origin
		if atNeighbor {
			expected = neighbor
		}
		current, err := clients[sender].Mouse.Position(ctx)
		if err != nil {
			return err
		}
		if current != expected {
			return errors.New("pointer position changed outside the test")
		}
		for _, button := range []makc.MouseButton{makc.ButtonLeft, makc.ButtonRight, makc.ButtonMiddle, makc.ButtonX1, makc.ButtonX2} {
			down, err := clients[sender].Mouse.Down(ctx, button)
			if err != nil {
				return err
			}
			if down {
				return errors.New("a mouse button is held; probe stopped")
			}
		}
		point := origin
		if sample%2 == 0 {
			point = neighbor
		}
		if err := clients[sender].Mouse.MoveTo(ctx, point.X, point.Y); err != nil {
			return err
		}
		atNeighbor = point == neighbor
		return nil
	})
	if err != nil {
		if ctx.Err() != nil {
			return errors.Join(err, ctx.Err())
		}
		return err
	}
	err = child.Wait()
	waited = true
	if err != nil {
		return fmt.Errorf("observer: %w", err)
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	return encoder.Encode(report)
}
