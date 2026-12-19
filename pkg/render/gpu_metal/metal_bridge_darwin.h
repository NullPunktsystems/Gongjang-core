#ifndef NULLPUNKT_METAL_BRIDGE_DARWIN_H
#define NULLPUNKT_METAL_BRIDGE_DARWIN_H

#include <stddef.h>
#include <stdint.h>

typedef struct NPMetalContext NPMetalContext;

typedef struct NPMetalProbeResult {
    int available;
    int max_msaa;
    char device_name[256];
    char driver_info[256];
    char reason[256];
} NPMetalProbeResult;

// Probes the default macOS Metal GPU device and supported MSAA sample counts.
void np_metal_probe(NPMetalProbeResult *out);

// Creates a Metal context with an offscreen MSAA render pipeline.
// Returns NULL if Metal is unavailable or pipeline compilation fails.
NPMetalContext *np_metal_create(int preferred_msaa, char *err_buf, size_t err_cap);

// Copies the active Metal device name, driver string, and resolved MSAA sample count.
void np_metal_info(NPMetalContext *ctx, char *device_buf, size_t device_cap,
                   char *driver_buf, size_t driver_cap, int *out_msaa);

// Renders into the 4x MSAA offscreen color+depth render target, resolves to a
// linear RGBA8 texture, and reads back tight-stride RGBA8 pixels into dst_rgba.
// If src_rgba is non-NULL (width * height * 4 bytes), it is uploaded and blitted
// through the MSAA render pass; otherwise the target is cleared to clear_rgba.
// Returns 0 on success, non-zero on failure.
int np_metal_render_frame(NPMetalContext *ctx, int width, int height,
                          const float clear_rgba[4], const uint8_t *src_rgba,
                          uint8_t *dst_rgba, char *err_buf, size_t err_cap);

// Releases all Metal GPU resources and frees ctx. Safe to call with NULL.
void np_metal_destroy(NPMetalContext *ctx);

#endif // NULLPUNKT_METAL_BRIDGE_DARWIN_H
