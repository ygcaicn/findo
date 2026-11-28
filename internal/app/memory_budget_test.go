package app

import (
	"io"
	"math"
	"runtime/debug"
	"testing"
)

func TestMemoryBudgetParsingAndExplicitRuntimeOverride(t *testing.T) {
	for _, example := range []struct {
		value string
		bytes int64
	}{{"", 0}, {"3GiB", 3 << 30}, {"1.5GiB", 1536 << 20}, {"3072MiB", 3 << 30}, {"3GB", 3_000_000_000}, {"off", math.MaxInt64}} {
		got, err := parseMemoryBudget(example.value)
		if err != nil || got != example.bytes {
			t.Fatalf("budget %s: %d %v", example.value, got, err)
		}
	}
	for _, value := range []string{"3", "-1GiB", "NaNGiB", "3unknown", "1MiB", "1e100GiB"} {
		if _, err := parseMemoryBudget(value); err == nil {
			t.Fatalf("accepted invalid budget %s", value)
		}
	}
	before := debug.SetMemoryLimit(-1)
	applyMemoryBudget(0)()
	if debug.SetMemoryLimit(-1) != before {
		t.Fatal("default changed the environment/runtime limit")
	}
	restore := applyMemoryBudget(3 << 30)
	if debug.SetMemoryLimit(-1) != 3<<30 {
		restore()
		t.Fatal("explicit budget was not applied")
	}
	restore()
	if debug.SetMemoryLimit(-1) != before {
		t.Fatal("budget did not restore the caller's setting")
	}
}

func TestMemoryBudgetCLIAndIndexFilteringRemainIndependent(t *testing.T) {
	root := incrementalRoot(t)
	for _, args := range [][]string{{root, "--max-memory", "3GiB", "--index", "-q", "!pack"}, {root, "--max-memory=3GiB", "--index"}} {
		opts, _, err := parseOptions(args, io.Discard)
		if err != nil || opts.maxMemory != 3<<30 || len(opts.indexRequests) != 1 || opts.indexRequests[0].meta.Roots[0].Path != root {
			t.Fatalf("budget/index args: %v %v", args, err)
		}
	}
}
