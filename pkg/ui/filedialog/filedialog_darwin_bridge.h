#ifndef NULLPUNKT_FILEDIALOG_DARWIN_BRIDGE_H
#define NULLPUNKT_FILEDIALOG_DARWIN_BRIDGE_H

#include <stddef.h>

// Runs a modal NSOpenPanel on the macOS main thread.
// exts_csv is an optional comma-separated list of bare extensions (e.g. "step,stp").
// Returns: 1 on selection (path written to out_path), 0 on cancel, -1 on error/unavailable.
int np_mac_open_panel(const char *title, const char *exts_csv,
                      char *out_path, size_t out_cap);

// Runs a modal NSSavePanel on the macOS main thread.
// Returns: 1 on selection (path written to out_path), 0 on cancel, -1 on error/unavailable.
int np_mac_save_panel(const char *title, const char *default_name,
                      const char *exts_csv, char *out_path, size_t out_cap);

#endif // NULLPUNKT_FILEDIALOG_DARWIN_BRIDGE_H
