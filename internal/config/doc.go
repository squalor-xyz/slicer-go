// Package config is the Go port of Python slicer/config.py.
//
// Config is the typed form of .slicer/config.json. New is the default
// config; Default is its config.json object, byte-identical to what Python
// `slicer init` writes. FromDict and Load read a config the way Python
// Config.from_dict and Config.load do: absent keys take their defaults, and
// a config written by an older schema loads without writes. A missing
// retired, started, review or reviewing role is back-filled into statuses.
// parked defaults only when statuses holds it, and the report requirement,
// dependency rule and issues repo keep their historical defaults. Unknown
// keys are ignored, and ToDict does not write them. Nulls follow Python's
// None. A null retired_status or started_status turns that role off, with
// no back-fill. A null boundary, done_dir or retired_dir loads and is
// written back as null, but done_dir and retired_dir may not both be null. A
// null id.prefix fails as an empty one. Validate makes Python's
// checks in Python's order, and each check gives Python's message (code
// config). Some details can differ. Type checks run while the config is
// read, before Validate, so a config with several problems may report a
// different one first. The text after the sync-regex message and the JSON
// decode errors comes from Go. A schema newer than SchemaVersion is
// schema_too_new.
//
// The status roles are SatisfyingStatuses (satisfies_dependencies, else
// done_status alone), InWork, HandedOffStatuses, SettledStatuses and
// FinishedStatuses. Folder maps done_status to done_dir and retired_status
// to retired_dir.
//
// Lookup, Set and Unset are the dotted-key reads and writes of
// `slicer config`. Set and Unset patch the raw config.json object: unknown
// keys and the order of the other keys are kept. They give the same messages
// and codes as Python: usage for a key that cannot be set, and
// bad_config_value for a value of the wrong type or a result that would not
// load. A write of the whole id object that would change the prefix, set or
// unset, is usage and names `slicer id-prefix`. Taking the lock, logging, writing the file and refusing an id.width
// change once items exist are left to the caller.
package config
