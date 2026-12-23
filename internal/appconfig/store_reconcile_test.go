package appconfig_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oslo254804746/tsubasa-manager/internal/appconfig"
	"github.com/oslo254804746/tsubasa-manager/internal/port"
)

func TestRejectNonMappingConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	for _, input := range []string{"", "# comment\n", "- node\n", "hello\n", "null\n", "---\n", "{}\n---\n{}\n"} {
		t.Run(fmt.Sprintf("%q", input), func(t *testing.T) {
			if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
				t.Fatal(err)
			}
			if store, _, err := appconfig.LoadOrDefault(path, path); err == nil || store != nil {
				t.Fatalf("invalid YAML %q was accepted", input)
			}
		})
	}
	if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, existed, err := appconfig.LoadOrDefault(path, path); err != nil || !existed {
		t.Fatalf("empty mapping should be valid: existed=%v err=%v", existed, err)
	}
}

func TestFileNodeEditsSurviveWriteback(t *testing.T) {
	db, allocator, dir := openTestDB(t)
	t.Setenv("FILE_NODE_EDITED", "edited.toml")
	t.Setenv("FILE_NODE_KEPT", "kept.txt")
	t.Setenv("FILE_NODE_GROUP", "Imported")
	inputs := map[string]string{
		"edited.toml": `exits = ["Original=203.0.113.20:15300"]
password = "first-pass"
tcp-insecure = true
[fec]
target = 0.02
`,
		"kept.txt": "tsubasa://second-pass@203.0.113.21:15300#Kept\n",
		"config.yaml": `nodes:
  - file: ${FILE_NODE_EDITED}
    name: Original
    socks_port: 24580
    group: ${FILE_NODE_GROUP}
  - file: ${FILE_NODE_KEPT} # keep this comment
`,
	}
	for file, input := range inputs {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(input), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "config.yaml")
	store, _, err := appconfig.LoadOrDefault(path, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyToDB(db, allocator); err != nil {
		t.Fatal(err)
	}
	nodes, err := db.ListStaticNodes()
	if err != nil || len(nodes) != 2 {
		t.Fatalf("expected two file nodes: count=%d err=%v", len(nodes), err)
	}
	edited := nodes[0]
	edited.Name = "Renamed"
	edited.Note = "Dashboard note"
	edited.Enabled = false
	if _, err := db.UpdateNode(edited); err != nil {
		t.Fatal(err)
	}
	if err := store.SyncFromDBAndSave(db); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "${FILE_NODE_EDITED}") || !strings.Contains(string(raw), "file: ${FILE_NODE_KEPT} # keep this comment") || !strings.Contains(string(raw), "group: ${FILE_NODE_GROUP}") {
		t.Fatalf("unexpected references after writeback:\n%s", raw)
	}
	if err := os.Remove(filepath.Join(dir, "edited.toml")); err != nil {
		t.Fatal(err)
	}
	store, _, err = appconfig.LoadOrDefault(path, path)
	if err != nil {
		t.Fatal(err)
	}
	fresh, freshAllocator, _ := openTestDB(t)
	if err := store.ApplyToDB(fresh, freshAllocator); err != nil {
		t.Fatal(err)
	}
	nodes, err = fresh.ListStaticNodes()
	if err != nil || len(nodes) != 2 {
		t.Fatalf("expected two nodes after reload: count=%d err=%v", len(nodes), err)
	}
	got := nodes[0]
	if got.Name != edited.Name || got.Note != edited.Note || got.Enabled || got.GroupName != edited.GroupName || got.SocksPort != 24580 || !got.TCPInsecure || got.FECTarget != 0.02 || nodes[1].Name != "Kept" {
		t.Fatalf("node edits, parameters or order did not survive reload: %+v", nodes)
	}
}

func TestPinnedPortsReservedBeforeAutomaticAllocation(t *testing.T) {
	for _, scenario := range []string{"first startup", "restart", "exhausted on restart"} {
		t.Run(scenario, func(t *testing.T) {
			db, allocator, dir := openTestDB(t)
			socksStart := freeTestPortRange(t, 28000)
			controlStart := freeTestPortRange(t, 29000)
			path := filepath.Join(dir, "config.yaml")
			apply := func(pinned bool, controlEnd int) error {
				input := fmt.Sprintf(`socks_port_start: %d
socks_port_end: %d
control_port_start: %d
control_port_end: %d
nodes:
  - uri: tsubasa://first@203.0.113.10:15300#Auto
`, socksStart, socksStart+3, controlStart, controlEnd)
				if pinned {
					input += fmt.Sprintf(`  - uri: tsubasa://second@203.0.113.11:15300#PinnedSOCKS
    socks_port: %d
  - uri: tsubasa://third@203.0.113.12:15300#PinnedControlRange
    socks_port: %d
`, socksStart, controlStart)
				}
				if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
					t.Fatal(err)
				}
				store, _, err := appconfig.LoadOrDefault(path, path)
				if err != nil {
					t.Fatal(err)
				}
				return store.ApplyToDB(db, allocator)
			}
			var existingID int64
			if scenario != "first startup" {
				if err := apply(false, controlStart+3); err != nil {
					t.Fatal(err)
				}
				nodes, err := db.ListStaticNodes()
				if err != nil || len(nodes) != 1 || nodes[0].SocksPort != socksStart || nodes[0].ControlPort != controlStart {
					t.Fatalf("expected one automatic node using the first ports: nodes=%+v err=%v", nodes, err)
				}
				existingID = nodes[0].ID
				allocator = port.NewAllocator(db)
			}
			if scenario == "exhausted on restart" {
				if err := apply(true, controlStart+1); err == nil {
					t.Fatal("expected exhausted control port range")
				}
				nodes, err := db.ListStaticNodes()
				if err != nil || len(nodes) != 1 || nodes[0].ID != existingID || nodes[0].SocksPort != socksStart || nodes[0].ControlPort != controlStart {
					t.Fatalf("allocation failure changed the existing node: nodes=%+v err=%v", nodes, err)
				}
			}
			if err := apply(true, controlStart+3); err != nil {
				t.Fatal(err)
			}
			nodes, err := db.ListStaticNodes()
			if err != nil || len(nodes) != 3 || nodes[1].SocksPort != socksStart || nodes[2].SocksPort != controlStart {
				t.Fatalf("expected pinned ports in YAML order: nodes=%+v err=%v", nodes, err)
			}
			if existingID != 0 && nodes[0].ID != existingID {
				t.Fatalf("automatic node was replaced: before=%d after=%d", existingID, nodes[0].ID)
			}
			used := make(map[int]bool)
			for _, n := range nodes {
				for _, p := range []int{n.SocksPort, n.ControlPort} {
					if p <= 0 || used[p] {
						t.Fatalf("reused or invalid port %d in %+v", p, nodes)
					}
					used[p] = true
				}
			}
		})
	}
}

func freeTestPortRange(t *testing.T, start int) int {
	t.Helper()
	for first := start; first < start+100; first += 4 {
		available := true
		for p := first; p < first+4; p++ {
			if !port.IsPortAvailable(p, true) {
				available = false
				break
			}
		}
		if available {
			return first
		}
	}
	t.Fatalf("no free test port range starting around %d", start)
	return 0
}
