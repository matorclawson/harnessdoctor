package main
import "testing"
func TestInstalledArchitectAgyDetection(t *testing.T) {
 if got := censusCLI("agy", []string{"/Users/rodbot/.local/bin/agy", "--model", "gemini-4-neon-high"}); got != "agy" { t.Fatalf("installed collector classifies agy as %q", got) }
}
