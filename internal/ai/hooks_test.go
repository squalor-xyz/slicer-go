package ai

import (
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
)

func obj(kv ...any) jsonio.Object {
	var o jsonio.Object
	for i := 0; i < len(kv); i += 2 {
		o = append(o, jsonio.Member{Key: kv[i].(string), Value: kv[i+1].(jsonio.Value)})
	}
	return o
}

func str(s string) jsonio.Value { return jsonio.String(s) }

func handler(command string, timeout int) jsonio.Value {
	return obj("type", str("command"), "command", str(command), "timeout", jsonio.Int(timeout))
}

func encoded(t *testing.T, v jsonio.Value) string {
	t.Helper()
	b, err := jsonio.EncodeCompact(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// snippetGroups is the snippet's one group for event.
func snippetGroups(event string) jsonio.Array {
	hooks, _ := lookup(HooksSettings(), "hooks").(jsonio.Object)
	groups, _ := lookup(hooks, event).(jsonio.Array)
	return groups
}

func TestHooksSettings_KeyOrderAndCommands(t *testing.T) {
	settings := HooksSettings()
	if len(settings) != 1 || settings[0].Key != "hooks" {
		t.Fatalf("settings keys = %v; want [hooks]", settings)
	}
	hooks := settings[0].Value.(jsonio.Object)
	if len(hooks) != 2 || hooks[0].Key != "SessionStart" || hooks[1].Key != "PreToolUse" {
		t.Fatalf("events = %v; want SessionStart, PreToolUse", hooks)
	}
	want := map[string]string{
		"SessionStart": `[{"matcher":"startup|clear|compact","hooks":[{"type":"command","command":"[ -d \"$CLAUDE_PROJECT_DIR/.slicer\" ] && slicer ai getting-started || true","timeout":30}]}]`,
		"PreToolUse":   `[{"matcher":"Read|Grep|Edit|Write","hooks":[{"type":"command","command":"slicer ai guard","timeout":10}]}]`,
	}
	for event, json := range want {
		if got := encoded(t, snippetGroups(event)); got != json+"\n" {
			t.Errorf("%s = %s; want %s", event, got, json)
		}
	}
}

func merge(t *testing.T, existing jsonio.Object, force bool) HookMerge {
	t.Helper()
	m, err := MergeHooks(existing, force)
	if err != nil {
		t.Fatalf("MergeHooks: %v", err)
	}
	return m
}

func TestMergeHooks_NoSettingsGetsTheSnippet(t *testing.T) {
	m := merge(t, jsonio.Object{}, false)
	if !m.Changed || len(m.Conflicts) != 0 || encoded(t, m.Settings) != encoded(t, HooksSettings()) {
		t.Errorf("merge = %+v; want the snippet and no conflict", m)
	}
}

func TestMergeHooks_KeepsOtherKeysAndGroups(t *testing.T) {
	user := obj("matcher", str("Read"), "hooks", jsonio.Array{obj("type", str("command"), "command", str("my-check"))})
	existing := obj(
		"permissions", obj("deny", jsonio.Array{str("Read(secret)")}),
		"hooks", obj("Stop", jsonio.Array{obj("hooks", jsonio.Array{})}, "PreToolUse", jsonio.Array{user}),
		"env", obj("LOCAL", str("yes")))
	m := merge(t, existing, false)
	if !m.Changed {
		t.Fatal("not changed")
	}
	var keys []string
	for _, member := range m.Settings {
		keys = append(keys, member.Key)
	}
	if got := keys[0] + "," + keys[1] + "," + keys[2]; got != "permissions,hooks,env" {
		t.Errorf("top-level keys = %s; want permissions,hooks,env", got)
	}
	hooks := lookup(m.Settings, "hooks").(jsonio.Object)
	if got := hooks[0].Key + "," + hooks[1].Key + "," + hooks[2].Key; got != "Stop,PreToolUse,SessionStart" {
		t.Errorf("events = %s; want Stop,PreToolUse,SessionStart", got)
	}
	pre := lookup(hooks, "PreToolUse").(jsonio.Array)
	if len(pre) != 2 || !equal(pre[0], user) || !equal(pre[1], snippetGroups("PreToolUse")[0]) {
		t.Errorf("PreToolUse = %s; want the user group, then the snippet group", encoded(t, pre))
	}
}

func TestMergeHooks_AlreadyInstalledChangesNothing(t *testing.T) {
	m := merge(t, HooksSettings(), false)
	if m.Changed || len(m.Conflicts) != 0 {
		t.Errorf("merge of the snippet itself = %+v; want unchanged", m)
	}
	// A group whose handlers equal the snippet's counts, whatever its matcher.
	custom := obj("hooks", obj(
		"SessionStart", jsonio.Array{obj("matcher", str("custom"), "hooks", lookup(snippetGroups("SessionStart")[0].(jsonio.Object), "hooks"))},
		"PreToolUse", jsonio.Array{obj("matcher", str("custom"), "hooks", lookup(snippetGroups("PreToolUse")[0].(jsonio.Object), "hooks"))}))
	if m := merge(t, custom, false); m.Changed || len(m.Conflicts) != 0 {
		t.Errorf("merge with equal handlers = %+v; want unchanged", m)
	}
}

// conflicting is the snippet with every handler's timeout changed to 99.
func conflicting() jsonio.Object {
	hooks := obj(
		"SessionStart", jsonio.Array{obj("matcher", str("startup|clear|compact"), "hooks", jsonio.Array{handler("[ -d \"$CLAUDE_PROJECT_DIR/.slicer\" ] && slicer ai getting-started || true", 99)})},
		"PreToolUse", jsonio.Array{obj("matcher", str("Read|Grep|Edit|Write"), "hooks", jsonio.Array{handler("slicer ai guard", 99)})})
	return obj("hooks", hooks)
}

func TestMergeHooks_ConflictRefusesWithoutForce(t *testing.T) {
	existing := conflicting()
	m := merge(t, existing, false)
	if len(m.Conflicts) != 2 || m.Conflicts[0] != "SessionStart" || m.Conflicts[1] != "PreToolUse" {
		t.Errorf("conflicts = %v; want [SessionStart PreToolUse]", m.Conflicts)
	}
	if !equal(m.Settings, existing) {
		t.Errorf("settings = %s; the groups must stay as they were", encoded(t, m.Settings))
	}
}

func TestMergeHooks_ForceReplacesTheSlicerGroupInPlace(t *testing.T) {
	user := obj("hooks", jsonio.Array{obj("type", str("command"), "command", str("user-command"))})
	existing := conflicting()
	hooks := lookup(existing, "hooks").(jsonio.Object)
	for i := range hooks {
		groups := hooks[i].Value.(jsonio.Array)
		hooks[i].Value = jsonio.Array{user, groups[0], user}
	}
	m := merge(t, existing, true)
	want := obj("hooks", obj(
		"SessionStart", jsonio.Array{user, snippetGroups("SessionStart")[0], user},
		"PreToolUse", jsonio.Array{user, snippetGroups("PreToolUse")[0], user}))
	if !equal(m.Settings, want) {
		t.Errorf("settings = %s; want %s", encoded(t, m.Settings), encoded(t, want))
	}
}

func TestMergeHooks_ForceKeepsUserHandlersOfAMixedGroup(t *testing.T) {
	lint := obj("type", str("command"), "command", str("my-lint"))
	old := handler("slicer ai guard", 99)
	existing := obj("hooks", obj("PreToolUse", jsonio.Array{obj("matcher", str("Read|Grep|Edit|Write"), "hooks", jsonio.Array{lint, old})}))
	m := merge(t, existing, true)
	want := obj("hooks", obj(
		"PreToolUse", jsonio.Array{obj("matcher", str("Read|Grep|Edit|Write"), "hooks", jsonio.Array{lint}), snippetGroups("PreToolUse")[0]},
		"SessionStart", snippetGroups("SessionStart")))
	if !equal(m.Settings, want) {
		t.Errorf("settings = %s; want %s", encoded(t, m.Settings), encoded(t, want))
	}
	again := merge(t, m.Settings, true)
	if again.Changed {
		t.Errorf("a second forced merge changed the settings: %s", encoded(t, again.Settings))
	}
}

func TestMergeHooks_ForceWithTheExactGroupDoesNotDuplicate(t *testing.T) {
	bash := obj("matcher", str("Bash"), "hooks", jsonio.Array{handler("slicer ai guard", 5)})
	pre := append(jsonio.Array{}, snippetGroups("PreToolUse")...)
	existing := obj("hooks", obj("PreToolUse", append(pre, bash), "SessionStart", snippetGroups("SessionStart")))
	m := merge(t, existing, true)
	if !equal(m.Settings, HooksSettings()) {
		t.Errorf("settings = %s; want exactly the snippet", encoded(t, m.Settings))
	}
}

func TestMergeHooks_EventThatIsNotAListIsRefused(t *testing.T) {
	_, err := MergeHooks(obj("hooks", obj("PreToolUse", obj())), false)
	if err == nil || err.Event != "PreToolUse" {
		t.Errorf("MergeHooks = %v; want an error naming PreToolUse", err)
	}
}

func TestEqual_IgnoresObjectOrderAndNumberSpelling(t *testing.T) {
	a := obj("a", jsonio.Int(1), "b", jsonio.Array{jsonio.Number("30")})
	b := obj("b", jsonio.Array{jsonio.Int(30)}, "a", jsonio.Number("1.0"))
	if !equal(a, b) {
		t.Error("equal({a:1,b:[30]}, {b:[30],a:1.0}) = false; Python's == is true")
	}
	if equal(a, obj("a", jsonio.Int(1))) || equal(jsonio.Array{jsonio.Int(1), jsonio.Int(2)}, jsonio.Array{jsonio.Int(2), jsonio.Int(1)}) {
		t.Error("equal ignored a missing key or the order of a list")
	}
}
