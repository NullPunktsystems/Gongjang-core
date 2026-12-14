//go:build !linux && !freebsd && !openbsd && !netbsd && !windows && !darwin

package filedialog

func pickOpenFile(string, string, string) (string, error) {
	return "", ErrUnavailable
}

func pickSaveFile(string, string, string, string) (string, error) {
	return "", ErrUnavailable
}
