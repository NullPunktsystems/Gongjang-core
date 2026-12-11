//go:build windows

package discordrpc

func isProcessAlive(pid int) bool {
	return pid > 0
}
