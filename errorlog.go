package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const logName = "everglow-sync.log"

// maxLog is the size at which the log starts over.
const maxLog = 256 << 10

// logError appends an error beside the app, so that it outlives the window.
// Failing to log is ignored: the error is already on screen.
func logError(where, message string) { appendLog(filepath.Join(exeDir(), logName), where, message) }

func appendLog(path, where, message string) {
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if st, err := os.Stat(path); err == nil && st.Size() > maxLog {
		flags = os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s [%s] %s\r\n", time.Now().Format(time.RFC3339), version, where, message)
}
