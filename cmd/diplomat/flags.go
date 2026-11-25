package main

import (
	"fmt"
	"strconv"
	"strings"
)

// flagSet holds parsed `--name value` options and `--name` switches.
type flagSet struct {
	values     map[string][]string
	switches   map[string]bool
	positional []string
}

// parseFlags parses args strictly: an unknown flag, a valued flag without its value, or more
// positional arguments than allowed is an error. A typo (`ratify T --optoin b`) must never fall
// back silently to a default. valued and switches list the accepted flag names, with the dashes.
func parseFlags(args []string, maxPositional int, valued []string, switches ...string) (*flagSet, error) {
	isValued, isSwitch := map[string]bool{}, map[string]bool{}
	for _, v := range valued {
		isValued[v] = true
	}
	for _, s := range switches {
		isSwitch[s] = true
	}
	f := &flagSet{values: map[string][]string{}, switches: map[string]bool{}}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case isSwitch[a]:
			f.switches[a] = true
		case isValued[a]:
			if i+1 >= len(args) {
				return nil, fmt.Errorf("%s needs a value", a)
			}
			i++
			f.values[a] = append(f.values[a], args[i])
		case strings.HasPrefix(a, "--"):
			return nil, fmt.Errorf("unknown option %s", a)
		default:
			if len(f.positional) >= maxPositional {
				return nil, fmt.Errorf("unexpected argument %q", a)
			}
			f.positional = append(f.positional, a)
		}
	}
	return f, nil
}

// get returns the last value given for name ("" if none).
func (f *flagSet) get(name string) string {
	v := f.values[name]
	if len(v) == 0 {
		return ""
	}
	return v[len(v)-1]
}

func (f *flagSet) all(name string) []string { return f.values[name] }

func (f *flagSet) given(name string) bool { return len(f.values[name]) > 0 }

func (f *flagSet) on(name string) bool { return f.switches[name] }

// list splits a comma-separated value ("" gives nil).
func (f *flagSet) list(name string) []string {
	v := f.get(name)
	if v == "" {
		return nil
	}
	return strings.Split(v, ",")
}

// intValue parses name as a positive integer into *dst when it was given.
func (f *flagSet) intValue(name string, dst *int) error {
	if !f.given(name) {
		return nil
	}
	n, err := strconv.Atoi(f.get(name))
	if err != nil || n < 1 {
		return fmt.Errorf("%s must be a positive integer", name)
	}
	*dst = n
	return nil
}

// floatValue parses name as a non-negative number into *dst when it was given.
func (f *flagSet) floatValue(name string, dst *float64) error {
	if !f.given(name) {
		return nil
	}
	x, err := strconv.ParseFloat(f.get(name), 64)
	if err != nil || x < 0 {
		return fmt.Errorf("%s must be a non-negative number", name)
	}
	*dst = x
	return nil
}
