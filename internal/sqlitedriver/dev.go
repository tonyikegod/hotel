//go:build devsqlite

// Build with -tags devsqlite to use the small cgo driver in internal/devsqlite
// (links the system libsqlite3). Only meant for environments where
// modernc.org/sqlite cannot be downloaded.
package sqlitedriver

import _ "hms/internal/devsqlite"
