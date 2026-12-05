package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseArgs(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want invocation
	}{
		{[]string{"ticket", "7"}, invocation{Kind: "ticket", Issue: "7"}},
		{[]string{"spec", "007"}, invocation{Kind: "spec", Issue: "7"}},
		{[]string{"ticket", "7", "--resume"}, invocation{Kind: "ticket", Issue: "7", Resume: true}},
		{[]string{"spec", "12", "--resume", "review"}, invocation{Kind: "spec", Issue: "12", Resume: true, Phase: "review"}},
		{[]string{"ticket", "7", "--adopt"}, invocation{Kind: "ticket", Issue: "7", Adopt: true}},
		{[]string{"spec", "12", "--adopt", "--resume", "review"}, invocation{Kind: "spec", Issue: "12", Adopt: true, Resume: true, Phase: "review"}},
	} {
		got, err := parseArgs(tc.args)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%v: got %+v, %v, want %+v", tc.args, got, err, tc.want)
		}
	}
}

func TestParseArgsRejects(t *testing.T) {
	for _, args := range [][]string{
		nil,
		{"ticket"},
		{"bug", "7"},
		{"ticket", "x"},
		{"ticket", "0"},
		{"ticket", "-1"},
		{"ticket", "7", "--from"},
		{"ticket", "7", "--from", "pr"},
		{"ticket", "7", "--resume", ""},
		{"spec", "7", "--resume", "pr", "extra"},
		{"ticket", "7", "--adopt", "--adopt"},
		{"ticket", "7", "--resume", "pr", "--adopt"},
	} {
		if _, err := parseArgs(args); err == nil || !strings.Contains(err.Error(), "usage") {
			t.Errorf("%q: %v", args, err)
		}
	}
}
