package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func dedicatedCoreConfigured(root string) (bool, error) {
	path := filepath.Join(root, ".sxf/config/access.local")
	source, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	inHerdr, seen, dedicated := false, false, false
	for i, raw := range strings.Split(string(source), "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case line == "" || strings.HasPrefix(line, "#"):
		case accessHeader(line):
			inHerdr = line == "[herdr]"
		case inHerdr:
			key, value, ok := strings.Cut(line, "=")
			value = strings.TrimSpace(value)
			if seen || !ok || strings.TrimSpace(key) != "core" || (value != "dedicated" && value != "shared") {
				return false, fmt.Errorf("%s line %d: [herdr] accepts one core setting (core = shared or core = dedicated)", path, i+1)
			}
			seen, dedicated = true, value == "dedicated"
		}
	}
	return dedicated, nil
}
