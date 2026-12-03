// Command pattern-check recognizes declared Playground cursor gestures.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/aiwaki/makc/examples/playground/internal/engine"
	"github.com/aiwaki/makc/examples/playground/internal/patterns"
	"github.com/aiwaki/makc/examples/playground/internal/replaygate"
	"github.com/aiwaki/makc/examples/playground/internal/routeopts"
)

const (
	maxPatterns   = 16
	maxPointBytes = 1024
	defaultWindow = 48
	usage         = "Usage: pattern-check [-live] [-announce-ready] [-duration time] [-idle time] [-window points] [-model model.json | name=scenario.json ...]\n       pattern-check -features < strokes.ndjson"
)

type detector interface {
	Observe(patterns.Point) (patterns.Match, bool, error)
	Finish() (patterns.Match, bool)
}

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "--help" || os.Args[1] == "-h") {
		fmt.Println(usage)
		return
	}
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "pattern-check: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, input io.Reader, output io.Writer) error {
	flags := flag.NewFlagSet("pattern-check", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	window := flags.Int("window", 0, "maximum points in a candidate")
	threshold := flags.Float64("distance", 0.075, "maximum mean normalized distance")
	live := flags.Bool("live", false, "read the cursor position on Windows instead of reading stdin")
	announce := flags.Bool("announce-ready", false, "emit a readiness record after the first cursor read")
	gate := flags.String("gate", "", "wait for makc-play before beginning observation")
	duration := flags.Duration("duration", 0, "stop live observation after this duration")
	idle := flags.Duration("idle", 300*time.Millisecond, "idle gap ending a stroke")
	modelPath := flags.String("model", "", "load a trained gesture model")
	routePath := flags.String("route-check", "", "check timed screen positions in a gated replay")
	features := flags.Bool("features", false, "export the training features of labeled strokes from stdin")
	var route routeopts.Options
	route.Bind(flags)
	if err := flags.Parse(args); err != nil {
		return err
	}
	args = flags.Args()
	if *announce && !*live {
		return errors.New("announce-ready requires live mode")
	}
	if *gate != "" && (!*live || !*announce) {
		return errors.New("gate requires live mode and readiness announcement")
	}
	if *routePath != "" && (*gate == "" || *modelPath != "" || len(args) != 0 || *features) {
		return errors.New("route-check requires a live replay gate and no other matcher")
	}
	if *routePath == "" && len(routeopts.ExplicitArgs(flags)) != 0 {
		return errors.New("route tolerance flags require -route-check")
	}
	if err := route.Validate(); err != nil {
		return err
	}
	if *features {
		if *live || len(args) != 0 || *modelPath != "" {
			return errors.New("features mode only reads labeled strokes from stdin")
		}
		return exportFeatures(input, output)
	}
	if *idle < 20*time.Millisecond || *idle > 2*time.Second {
		return errors.New("idle gap must be between 20ms and 2s")
	}
	if *duration < 0 || (!*live && *duration != 0) {
		return errors.New("duration requires live mode and must not be negative")
	}

	var matcher detector
	var err error
	if *routePath != "" {
		var steps []engine.Step
		steps, err = readScenario(*routePath)
		if err == nil {
			matcher, err = compileRoute(steps, route)
		}
	} else if *modelPath != "" {
		if len(args) != 0 {
			return errors.New("choose either a model or named templates")
		}
		if *window == 0 {
			*window = patterns.MaxWindow
		}
		matcher, err = loadModel(*modelPath, *window)
	} else {
		if *window == 0 {
			*window = defaultWindow
		}
		matcher, err = loadTemplates(args, *window, *threshold)
	}
	if err != nil {
		return err
	}
	if *live {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		if *duration != 0 {
			timed, cancel := context.WithTimeout(ctx, *duration)
			defer cancel()
			ctx = timed
		}
		return followCursor(ctx, output, matcher, *idle, *announce, replaygate.Dir(*gate), cursorPosition)
	}
	if *modelPath != "" {
		return streamWithIdle(input, output, matcher, *idle)
	}
	return stream(input, output, matcher)
}

func loadModel(path string, window int) (*patterns.LearnedMatcher, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	model, err := patterns.ReadModel(file)
	if err != nil {
		return nil, fmt.Errorf("model: %w", err)
	}
	return patterns.NewLearnedMatcher(model, window)
}

func loadTemplates(args []string, window int, threshold float64) (*patterns.Matcher, error) {
	if len(args) < 1 || len(args) > maxPatterns {
		return nil, errors.New(usage)
	}
	compiled := make([]patterns.Template, 0, len(args))
	names := make(map[string]bool)
	for _, arg := range args {
		name, path, ok := strings.Cut(arg, "=")
		if !ok || path == "" || !validName(name) {
			return nil, fmt.Errorf("invalid named pattern %q", arg)
		}
		if names[name] {
			return nil, fmt.Errorf("duplicate pattern %q", name)
		}
		names[name] = true
		steps, err := readScenario(path)
		if err != nil {
			return nil, fmt.Errorf("pattern %q: %w", name, err)
		}
		p, err := compile(name, steps)
		if err != nil {
			return nil, fmt.Errorf("pattern %q: %w", name, err)
		}
		compiled = append(compiled, p)
	}
	return patterns.NewMatcher(compiled, window, threshold)
}

func readScenario(path string) ([]engine.Step, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	steps, err := engine.ReadScenario(file)
	return steps, errors.Join(err, file.Close())
}

func cursorPlan(steps []engine.Step) (engine.Inspection, error) {
	firstMove := true
	for i, step := range steps {
		switch step.Kind {
		case "pause":
		case "move":
			if firstMove && step.Relative {
				return engine.Inspection{}, fmt.Errorf("step %d: the first move must be an absolute anchor", i+1)
			}
			firstMove = false
		default:
			return engine.Inspection{}, fmt.Errorf("step %d: cursor scenarios contain only moves and pauses", i+1)
		}
	}
	plan, err := engine.Inspect(steps)
	if err != nil {
		p := engine.DescribeError(err)
		if p.Step >= 0 {
			return engine.Inspection{}, fmt.Errorf("step %d: %s", p.Step+1, p.Message)
		}
		return engine.Inspection{}, err
	}
	return plan, nil
}

func compile(name string, steps []engine.Step) (patterns.Template, error) {
	plan, err := cursorPlan(steps)
	if err != nil {
		return patterns.Template{}, err
	}
	points := make([]patterns.Point, 0, len(plan.Path)-1)
	for _, p := range plan.Path[1:] {
		points = append(points, patterns.Point{X: float64(p.X), Y: float64(p.Y)})
	}
	return patterns.Compile(name, points)
}

func stream(input io.Reader, output io.Writer, matcher detector) error {
	encoder := json.NewEncoder(output)
	return scanPoints(input, func(point patterns.Point) error {
		return reportPoint(encoder, matcher, point)
	})
}

func streamWithIdle(input io.Reader, output io.Writer, matcher detector, idle time.Duration) error {
	points := make(chan patterns.Point)
	done := make(chan error, 1)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		done <- scanPoints(input, func(p patterns.Point) error {
			select {
			case points <- p:
				return nil
			case <-stop:
				return context.Canceled
			}
		})
	}()
	timer := time.NewTimer(idle)
	timer.Stop()
	defer timer.Stop()
	encoder := json.NewEncoder(output)
	var last patterns.Point
	active := false
	for {
		select {
		case p := <-points:
			if active && p == last {
				continue
			}
			if err := reportPoint(encoder, matcher, p); err != nil {
				return err
			}
			active, last = true, p
			timer.Reset(idle)
		case <-timer.C:
			active = false
			if err := reportFinish(encoder, matcher); err != nil {
				return err
			}
		case err := <-done:
			if err != nil {
				return err
			}
			return reportFinish(encoder, matcher)
		}
	}
}

type pointRecord struct {
	X *float64 `json:"x"`
	Y *float64 `json:"y"`
}

func (p pointRecord) point() (patterns.Point, bool) {
	if p.X == nil || p.Y == nil {
		return patterns.Point{}, false
	}
	return patterns.Point{X: *p.X, Y: *p.Y}, true
}

func scanPoints(input io.Reader, consume func(patterns.Point) error) error {
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 256), maxPointBytes)
	var record int
	for scanner.Scan() {
		record++
		var raw pointRecord
		if err := json.Unmarshal(scanner.Bytes(), &raw); err != nil {
			return fmt.Errorf("record %d is not a point: %w", record, err)
		}
		point, ok := raw.point()
		if !ok {
			return fmt.Errorf("record %d requires x and y", record)
		}
		if err := consume(point); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func reportPoint(encoder *json.Encoder, matcher detector, point patterns.Point) error {
	match, ok, err := matcher.Observe(point)
	if err != nil || !ok {
		return err
	}
	return encoder.Encode(match)
}

func reportFinish(encoder *json.Encoder, matcher detector) error {
	if match, ok := matcher.Finish(); ok {
		return encoder.Encode(match)
	}
	return nil
}

func followCursor(ctx context.Context, output io.Writer, matcher detector, idleTimeout time.Duration, announce bool, gate replaygate.Dir, position func() (patterns.Point, error)) error {
	_, fixedRoute := matcher.(*routeMatcher)
	last, err := position()
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(output)
	if announce {
		if _, err := fmt.Fprintln(output, patterns.ReadyLine); err != nil {
			return err
		}
	}
	if gate != "" {
		if err := gate.Wait(ctx, replaygate.Arm); err != nil {
			return err
		}
		last, err = position()
		if err != nil {
			return err
		}
	}
	if err := reportPoint(encoder, matcher, last); err != nil {
		return err
	}
	if gate != "" {
		if _, err := fmt.Fprintln(output, patterns.ArmedLine); err != nil {
			return err
		}
	}
	ticker := time.NewTicker(time.Second / 120)
	defer ticker.Stop()
	lastMoved := time.Now()
	idle := false
	for {
		select {
		case <-ctx.Done():
			return nil
		case now := <-ticker.C:
			point, err := position()
			if err != nil {
				return err
			}
			if point == last {
				if !idle && now.Sub(lastMoved) >= idleTimeout {
					if err := reportFinish(encoder, matcher); err != nil {
						return err
					}
					idle = true
				}
				continue
			}
			if idle && !fixedRoute {
				if err := reportPoint(encoder, matcher, last); err != nil {
					return err
				}
			}
			if err := reportPoint(encoder, matcher, point); err != nil {
				return err
			}
			last, lastMoved, idle = point, now, false
		}
	}
}

func validName(name string) bool {
	if len(name) == 0 || len(name) > 64 {
		return false
	}
	for _, ch := range name {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' ||
			ch >= '0' && ch <= '9' || ch == '-' || ch == '_') {
			return false
		}
	}
	return true
}
