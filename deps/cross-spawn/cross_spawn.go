// Package crossspawn binds the npm `cross-spawn` package to scriptgo's node:child_process runtime.
package crossspawn

import (
	"scriptgo/rt"
	node_child_process "scriptgo/rt/node/childprocess"
)

// Default implements `crossSpawn(command, args?, options?)`.
func Default(command string, rest ...rt.Value) *node_child_process.ChildProcess {
	return node_child_process.Spawn(command, rest...)
}

// Sync implements `crossSpawn.sync(command, args?, options?)`.
func Sync(command string, rest ...rt.Value) *node_child_process.SpawnSyncResult {
	return node_child_process.SpawnSync(command, rest...)
}
