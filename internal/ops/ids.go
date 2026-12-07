package ops

import (
	"slices"

	"github.com/squalor-xyz/slicer-go/internal/ids"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// SetIDPrefix changes the prefix new ids get, in the index and the config
// together, as Python set_id_prefix. Only the case can change
// (ids.CheckPrefixChange), so no existing id is renamed. It returns the old
// prefix of the index and whether it wrote anything: when the index and the
// config both hold newPrefix it writes and logs nothing. Running it again
// when the config lags the index (a hand edit, or a crash between the two
// writes) brings the config back in step.
func SetIDPrefix(st *store.State, newPrefix string) (string, bool, error) {
	if err := ids.CheckPrefixChange(st.Index, newPrefix); err != nil {
		return "", false, err
	}
	old := st.Index.IDPrefix
	if old == newPrefix && st.Config.IDPrefix == newPrefix {
		return old, false, nil
	}
	st.Index.IDPrefix = newPrefix
	if err := st.SaveIndex(); err != nil {
		return "", false, err
	}
	if err := saveConfigPrefix(st, newPrefix); err != nil {
		return "", false, err
	}
	st.Config.IDPrefix = newPrefix
	if err := Record(st, "*", "id_prefix", old, newPrefix, "", ""); err != nil {
		return "", false, err
	}
	return old, true, nil
}

// saveConfigPrefix writes prefix as id.prefix of config.json, touching no
// other key; an "id" that is not an object is replaced.
func saveConfigPrefix(st *store.State, prefix string) error {
	raw, err := st.ConfigRaw()
	if err != nil {
		return err
	}
	at := slices.IndexFunc(raw, func(m jsonio.Member) bool { return m.Key == "id" })
	if at < 0 {
		at = len(raw)
		raw = append(raw, jsonio.Member{Key: "id"})
	}
	ident, _ := raw[at].Value.(jsonio.Object)
	value := jsonio.Member{Key: "prefix", Value: jsonio.String(prefix)}
	if n := slices.IndexFunc(ident, func(m jsonio.Member) bool { return m.Key == "prefix" }); n >= 0 {
		ident[n] = value
	} else {
		ident = append(ident, value)
	}
	raw[at].Value = ident
	return st.SaveConfigRaw(raw)
}
