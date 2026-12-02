package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

type (
	model struct{ Name, Effort string }
	role  struct {
		Name  string
		Model model
	}
	phase struct {
		Name, Skill string
		Lead        model
		Roles       []role
	}
)

var (
	validKey   = regexp.MustCompile(`^[a-z0-9-]+$`)
	validModel = regexp.MustCompile(`^[^:\s]+:[^:\s]+$`)
)

func parseConfig(source string) ([]phase, error) {
	var phases []phase
	var problems []error
	var current *phase
	var heading int
	names := map[string]bool{}
	var keys map[string]bool
	report := func(line int, message string) { problems = append(problems, fmt.Errorf("line %d: %s", line, message)) }
	finish := func() {
		if current == nil {
			return
		}
		for _, required := range []string{"skill", "lead"} {
			if !keys[required] {
				report(heading, "missing "+required)
			}
		}
	}
	for i, line := range strings.Split(source, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if name, ok := strings.CutPrefix(line, "## "); ok {
			finish()
			heading = i + 1
			if !validKey.MatchString(name) || len(name) > 16 {
				report(heading, "invalid phase name "+name)
			}
			if names[name] {
				report(heading, "duplicate phase "+name)
			}
			names[name] = true
			phases = append(phases, phase{Name: name})
			current = &phases[len(phases)-1]
			keys = map[string]bool{}
			continue
		}
		if current == nil || strings.TrimSpace(line) == "" || strings.HasPrefix(line, "    ") {
			continue
		}
		key, value, ok := strings.Cut(line, ": ")
		if !ok {
			report(i+1, "expected key: value")
			continue
		}
		if !validKey.MatchString(key) {
			report(i+1, "invalid key "+key)
		}
		if keys[key] {
			report(i+1, "duplicate key "+key)
		}
		keys[key] = true
		value = strings.TrimSpace(value)
		if value == "" {
			report(i+1, "empty value for "+key)
			continue
		}
		if key == "skill" {
			if value == "." || value == ".." || strings.ContainsAny(value, "/\\") || strings.ContainsFunc(value, unicode.IsSpace) {
				report(i+1, "invalid skill "+value)
			}
			current.Skill = value
			continue
		}
		if !validModel.MatchString(value) {
			report(i+1, "expected model:effort for "+key)
			continue
		}
		name, effort, _ := strings.Cut(value, ":")
		m := model{name, effort}
		if key == "lead" {
			current.Lead = m
		} else {
			current.Roles = append(current.Roles, role{key, m})
		}
	}
	finish()
	if len(phases) == 0 {
		report(1, "no phases defined")
	}
	return phases, errors.Join(problems...)
}
