//go:build debug

package plugin

import "log"

func debugTrace(format string, args ...any) {
	log.Printf("[fireworks-nexus] "+format, args...)
}
