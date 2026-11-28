package app

import (
	"bytes"
	"reflect"
	"testing"
)

func TestCleanupCommandMatchesExplicitQuery(t *testing.T) {
	_, root, _ := queryFixture(t)
	for _, filters := range [][]string{nil, {"-type", "d", "-name", "target"}, {"--", "-x"}} {
		var shortcut, explicit bytes.Buffer
		args := append([]string{"cleanup", root, "--explain"}, filters...)
		if err := Run(args, &shortcut); err != nil {
			t.Fatal(err)
		}
		args = append([]string{root, "-q", "rule:cleanup", "--explain"}, filters...)
		if err := Run(args, &explicit); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(shortcut.Bytes(), explicit.Bytes()) {
			t.Fatalf("cleanup changed query semantics:\n%s\n%s", shortcut.String(), explicit.String())
		}
	}
}
