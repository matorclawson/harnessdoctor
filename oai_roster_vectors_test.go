package main

import (
	"bufio"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"
	"time"
)

// The pinned fixture is proposed interoperability data, not a frozen contract.
func TestProposedOAIRosterSharedVectors(t *testing.T) {
	f, err := os.Open("testdata/oai-roster-v1/vectors-5fe24ab.jsonl.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	scanner := bufio.NewScanner(z)
	scanner.Buffer(make([]byte, 4096), 12<<20)
	count := 0
	for scanner.Scan() {
		var v struct {
			Case           string `json:"case"`
			Document       string `json:"document"`
			DocumentBase64 string `json:"document_base64"`
			Valid          bool   `json:"valid"`
			Now            string `json:"now"`
			Freshness      string `json:"freshness"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		if v.Case == "" {
			t.Fatal("unnamed vector")
		}
		count++
		data := []byte(v.Document)
		if v.DocumentBase64 != "" {
			data, err = base64.StdEncoding.DecodeString(v.DocumentBase64)
			if err != nil {
				t.Fatalf("%s: %v", v.Case, err)
			}
		}
		roster, err := parseOAIRoster(data)
		if (err == nil) != v.Valid {
			t.Errorf("%s: valid=%v, error=%v", v.Case, v.Valid, err)
			continue
		}
		if !v.Valid {
			continue
		}
		now, err := time.Parse(time.RFC3339Nano, v.Now)
		if err != nil {
			t.Fatalf("%s: %v", v.Case, err)
		}
		if got := oaiRosterFreshness(roster.ExportedAt, now, 15*time.Minute, 2*time.Minute); got != v.Freshness {
			t.Errorf("%s: freshness=%s, want %s", v.Case, got, v.Freshness)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if count != 33 {
		t.Fatalf("got %d vectors; fixture incomplete", count)
	}
}
