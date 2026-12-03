// Package routeopts defines the shared CLI options for fixed route assertions.
package routeopts

import (
	"errors"
	"flag"
	"time"
)

type Options struct {
	Radius float64
	Early  time.Duration
	Late   time.Duration
}

func Defaults() Options {
	return Options{Radius: 3, Early: 50 * time.Millisecond, Late: 250 * time.Millisecond}
}

func (o *Options) Bind(flags *flag.FlagSet) {
	defaults := Defaults()
	flags.Float64Var(&o.Radius, "route-radius", defaults.Radius, "maximum checkpoint radius in pixels")
	flags.DurationVar(&o.Early, "route-early", defaults.Early, "maximum time before a scheduled checkpoint")
	flags.DurationVar(&o.Late, "route-late", defaults.Late, "maximum time after a scheduled checkpoint")
}

func (o Options) Validate() error {
	if !(o.Radius >= 0 && o.Radius <= 50) {
		return errors.New("-route-radius must be between 0 and 50 pixels")
	}
	if o.Early < 0 || o.Early > 2*time.Second {
		return errors.New("-route-early must be between 0 and 2s")
	}
	if o.Late < 0 || o.Late > 2*time.Second {
		return errors.New("-route-late must be between 0 and 2s")
	}
	return nil
}

func ExplicitArgs(flags *flag.FlagSet) []string {
	var args []string
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "route-radius", "route-early", "route-late":
			args = append(args, "-"+f.Name, f.Value.String())
		}
	})
	return args
}
