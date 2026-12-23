package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

type (
	model struct {
		Name, Effort string
		Harness      string `json:",omitempty"`
		Provider     string `json:",omitempty"`
	}
	role struct {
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
	codexModel = regexp.MustCompile(`^(gpt-|o[0-9])`)
)

func legacyModel(name, effort string) model {
	program := "claude"
	if codexModel.MatchString(name) {
		program = "codex"
	}
	return model{Name: name, Effort: effort, Harness: program}
}

func validPiField(value string) bool {
	return value != "" && !strings.Contains(value, ":") && !strings.ContainsFunc(value, unicode.IsSpace)
}

func parseModel(value string) (model, bool) {
	if !strings.HasPrefix(value, "pi:") {
		name, effort, _ := strings.Cut(value, ":")
		return legacyModel(name, effort), validModel.MatchString(value)
	}
	parts := strings.Split(value, ":")
	if len(parts) < 4 {
		return model{}, false
	}
	for _, part := range parts {
		if !validPiField(part) {
			return model{}, false
		}
	}
	return model{
		Harness: "pi", Provider: parts[1],
		Name: strings.Join(parts[2:len(parts)-1], ":"), Effort: parts[len(parts)-1],
	}, true
}

func (m model) String() string {
	if m.Harness == "pi" {
		return "pi:" + m.Provider + ":" + m.Name + ":" + m.Effort
	}
	return m.Name + ":" + m.Effort
}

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
		m, valid := parseModel(value)
		if !valid {
			expected := "model:effort"
			if strings.HasPrefix(value, "pi:") {
				expected = "pi:<provider>:<model>:<effort>"
			}
			report(i+1, "expected "+expected+" for "+key)
			continue
		}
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
