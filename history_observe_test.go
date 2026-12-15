package main

import (
	"context"
	"reflect"
	"testing"
)

func TestHistoryObservationOrderAndCancellation(t *testing.T) {
	var order []string
	rows := map[string]transcript{"a": {pid: 7}, "b": {pid: 7}}
	sample := func(context.Context) map[string]transcript { order = append(order, "sample"); return rows }
	scan := func(context.Context) historyScan { order = append(order, "scan"); return historyScan{} }
	gen := func(pid int) (historyGeneration, bool) {
		order = append(order, "generation")
		return historyGeneration{pid: pid, start: 1}, true
	}
	observeHistory(context.Background(), sample, scan, gen)
	want := []string{"sample", "generation", "scan", "sample", "generation"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	ctx, cancel := context.WithCancel(context.Background())
	order = nil
	cancelledScan := func(context.Context) historyScan { order = append(order, "scan"); cancel(); return historyScan{} }
	if got := observeHistory(ctx, sample, cancelledScan, gen); len(got) != 0 {
		t.Fatalf("cancelled match: %v", got)
	}
	want = []string{"sample", "generation", "scan"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("cancelled order = %v, want %v", order, want)
	}
}
