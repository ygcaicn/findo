package app

import (
	"math/rand"
	"slices"
	"testing"
)

func TestRowOrderRankSelectAndLocalRemoval(t *testing.T) {
	for _, count := range []int{0, 1, 63, 64, 65, 1023, 1024, 1025, 10000} {
		ids := make([]uint32, count)
		for index := range ids {
			ids[index] = uint32(index + 1)
		}
		order := newRowOrder(ids)
		live := append([]uint32(nil), ids...)
		random := rand.New(rand.NewSource(7))
		for attempt := 0; attempt < min(count, 500); attempt++ {
			rank := random.Intn(len(live))
			id := live[rank]
			if found, exists := order.at(rank); !exists || found != id {
				t.Fatalf("n=%d rank=%d got=%d", count, rank, found)
			}
			if actual, exists := order.remove(id); !exists || actual != rank {
				t.Fatal("incorrect remove rank")
			}
			live = slices.Delete(live, rank, rank+1)
			for _, check := range []int{0, len(live) / 2, len(live) - 1} {
				if check < 0 || check >= len(live) {
					continue
				}
				if actual, ok := order.at(check); !ok || actual != live[check] {
					t.Fatalf("rank/select after removal n=%d rank=%d", count, check)
				}
			}
		}
		if order.count != len(live) {
			t.Fatal("incorrect active count")
		}
	}
}

func TestRowOrderAppendAcrossBlocksWithLocalDeletes(t *testing.T) {
	order := newRowOrder(nil)
	var live []uint32
	next := uint32(100000)
	for _, amount := range []int{1, 63, 1023, 2, 2049, 10000, 16384} {
		ids := make([]uint32, amount)
		for i := range ids {
			ids[i] = next
			next += 7
		}
		order.appendIDs(ids)
		live = append(live, ids...)
		for _, rank := range []int{0, len(live) / 2, len(live) - 1} {
			id, ok := order.at(rank)
			if !ok || id != live[rank] {
				t.Fatalf("append at rank %d: got %d expected %d", rank, id, live[rank])
			}
		}
		rank := len(live) / 2
		id := live[rank]
		order.remove(id)
		live = slices.Delete(live, rank, rank+1)
		if order.count != len(live) {
			t.Fatal("count after append/delete")
		}
	}
	for rank, id := range live {
		if got, ok := order.at(rank); !ok || got != id {
			t.Fatalf("rank %d", rank)
		}
		if got, ok := order.rank(id); !ok || got != rank {
			t.Fatal("ID rank")
		}
	}
}
