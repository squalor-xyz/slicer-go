package ops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/store"
)

// When the config lags the index (a hand edit, or a crash between the two
// writes), running the change again brings the config back in step; once both
// hold the prefix it is a no-op.
func TestSetIDPrefix_ConfigLagsIndex_RerunRepairs(t *testing.T) {
	root := project(t)
	st := load(t, root)
	configPath := filepath.Join(root, store.DirName, store.ConfigName)
	indexPrefix := st.Index.IDPrefix
	if indexPrefix != "S" || len(st.Index.Items) == 0 {
		t.Fatalf("fixture: prefix %q, %d items; want S and an item", indexPrefix, len(st.Index.Items))
	}
	// No "id" key at all: the config then reads the default prefix S.
	if err := os.WriteFile(configPath, []byte("{\"boundary\": \"B\"}\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	st.Index.IDPrefix = "s"
	if err := st.SaveIndex(); err != nil {
		t.Fatal(err)
	}
	st = load(t, root)
	logPath := filepath.Join(root, store.DirName, store.LogName)
	logged, _ := os.ReadFile(logPath)

	old, wrote, err := SetIDPrefix(st, "s")
	if err != nil || old != "s" || !wrote {
		t.Fatalf("SetIDPrefix = %q, %v, %v; want s, true, nil", old, wrote, err)
	}
	// The loaded state follows the file, so a render that follows sees it.
	if st.Config.IDPrefix != "s" {
		t.Errorf("st.Config.IDPrefix = %q; want s", st.Config.IDPrefix)
	}
	config, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if want := "{\n  \"boundary\": \"B\",\n  \"id\": {\n    \"prefix\": \"s\"\n  }\n}\n"; string(config) != want {
		t.Errorf("config.json = %q; want %q", config, want)
	}
	after, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimPrefix(string(after), string(logged))
	if want := `"item": "*", "action": "id_prefix", "from": "s", "to": "s"`; strings.Count(line, "\n") != 1 || !strings.Contains(line, want) {
		t.Errorf("new history = %q; want one line holding %s", line, want)
	}

	before := snapshot(t, filepath.Join(root, store.DirName))
	old, wrote, err = SetIDPrefix(load(t, root), "s")
	if err != nil || old != "s" || wrote {
		t.Errorf("rerun = %q, %v, %v; want s, false, nil", old, wrote, err)
	}
	if diff := changed(before, snapshot(t, filepath.Join(root, store.DirName))); len(diff) != 0 {
		t.Errorf("rerun changed %v", diff)
	}
}
