//go:build !devsqlite

// Package sqlitedriver registers the SQLite driver under the name "sqlite".
//
// Normal builds use modernc.org/sqlite: pure Go, no C compiler needed, so the
// same code cross-compiles to Windows (hotel PCs) and Linux (the VPS).
package sqlitedriver

import _ "modernc.org/sqlite"
