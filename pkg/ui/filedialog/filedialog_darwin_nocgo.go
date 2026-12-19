//go:build darwin && !cgo

package filedialog

func pickOpenFile(title, filterLabel, pattern string) (string, error) {
	return invokeFallbackPicker(Request{
		Mode:        ModeOpen,
		Title:       title,
		FilterLabel: filterLabel,
		Pattern:     pattern,
	})
}

func pickSaveFile(title, defaultName, filterLabel, pattern string) (string, error) {
	chosen, err := invokeFallbackPicker(Request{
		Mode:        ModeSave,
		Title:       title,
		DefaultName: defaultName,
		FilterLabel: filterLabel,
		Pattern:     pattern,
	})
	if err != nil {
		return "", err
	}
	return EnforceSaveExtension(chosen, pattern), nil
}
