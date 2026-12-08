package config

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

var durationType = reflect.TypeOf(time.Duration(0))

// checkSchema validates the resolved YAML tree against the File type, using
// the yaml struct tags. Errors carry the YAML path and the line of the
// original document, and never echo a value (values may come from secrets).
func checkSchema(n *yaml.Node, t reflect.Type, path string) []error {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null" {
		return nil
	}
	here := path
	if here == "" {
		here = "config"
	}
	bad := func(format string, a ...any) []error {
		return []error{fmt.Errorf("%s: %s (line %d)", here, fmt.Sprintf(format, a...), n.Line)}
	}

	switch {
	case t.Kind() == reflect.Struct:
		if n.Kind != yaml.MappingNode {
			return bad("must be a mapping")
		}
		return checkStruct(n, t, path)
	case t.Kind() == reflect.Slice:
		if n.Kind != yaml.SequenceNode {
			return bad("must be a list")
		}
		var errs []error
		for i, c := range n.Content {
			errs = append(errs, checkSchema(c, t.Elem(), fmt.Sprintf("%s[%d]", path, i))...)
		}
		return errs
	case n.Kind != yaml.ScalarNode:
		return bad("must be a single value")
	case t == durationType:
		if _, err := time.ParseDuration(n.Value); err != nil {
			return bad("must be a duration such as 60s")
		}
	case t.Kind() == reflect.Int:
		if _, err := strconv.Atoi(n.Value); err != nil {
			return bad("must be an integer")
		}
	case t.Kind() == reflect.Bool:
		if n.ShortTag() != "!!bool" {
			return bad("must be true or false")
		}
	}
	return nil
}

func checkStruct(n *yaml.Node, t reflect.Type, path string) []error {
	fields := map[string]reflect.Type{}
	for i := 0; i < t.NumField(); i++ {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("yaml"), ",")
		if name != "" && name != "-" {
			fields[name] = t.Field(i).Type
		}
	}
	var errs []error
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, val := n.Content[i], n.Content[i+1]
		p := joinPath(path, key.Value)
		ft, ok := fields[key.Value]
		if !ok {
			errs = append(errs, fmt.Errorf("%s: unknown key (line %d)", p, key.Line))
			continue
		}
		errs = append(errs, checkSchema(val, ft, p)...)
	}
	return errs
}
