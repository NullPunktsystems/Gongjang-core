//go:build darwin && cgo

#import <Foundation/Foundation.h>
#import <Metal/Metal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "metal_bridge_darwin.h"

@interface NPMetalContextObj : NSObject {
@public
    id<MTLDevice> device;
    id<MTLCommandQueue> queue;
    id<MTLRenderPipelineState> blitPipeline;
    id<MTLDepthStencilState> depthState;
    id<MTLSamplerState> sampler;

    id<MTLTexture> msaaColorTex;
    id<MTLTexture> msaaDepthTex;
    id<MTLTexture> resolveTex;
    id<MTLTexture> uploadTex;

    int width;
    int height;
    int msaa;
    char deviceName[256];
    char driverInfo[256];
}
@end

@implementation NPMetalContextObj
@end

static NSString *const kNPBlitMSLSource = @""
"#include <metal_stdlib>\n"
"using namespace metal;\n"
"struct VSOut {\n"
"    float4 pos [[position]];\n"
"    float2 uv;\n"
"};\n"
"vertex VSOut np_blit_vs(uint vid [[vertex_id]]) {\n"
"    float2 p = float2((vid == 1) ? 3.0 : -1.0, (vid == 2) ? -3.0 : 1.0);\n"
"    VSOut out;\n"
"    out.pos = float4(p, 0.0, 1.0);\n"
"    out.uv = float2((p.x + 1.0) * 0.5, (1.0 - p.y) * 0.5);\n"
"    return out;\n"
"}\n"
"fragment float4 np_blit_fs(VSOut in [[stage_in]],\n"
"                           texture2d<float> tex [[texture(0)]],\n"
"                           sampler samp [[sampler(0)]]) {\n"
"    return tex.sample(samp, in.uv);\n"
"}\n";

static void copy_cstr(char *dst, size_t cap, const char *src) {
    if (!dst || cap == 0) {
        return;
    }
    if (!src) {
        dst[0] = '\0';
        return;
    }
    snprintf(dst, cap, "%s", src);
}

static int resolve_msaa_samples(id<MTLDevice> dev, int preferred) {
    int candidates[4] = {preferred, 4, 2, 1};
    for (int i = 0; i < 4; i++) {
        int s = candidates[i];
        if (s != 1 && s != 2 && s != 4 && s != 8) {
            continue;
        }
        if ([dev supportsTextureSampleCount:(NSUInteger)s]) {
            return s;
        }
    }
    return 1;
}

void np_metal_probe(NPMetalProbeResult *out) {
    if (!out) {
        return;
    }
    memset(out, 0, sizeof(*out));
    @autoreleasepool {
        id<MTLDevice> dev = MTLCreateSystemDefaultDevice();
        if (!dev) {
            out->available = 0;
            out->max_msaa = 1;
            copy_cstr(out->reason, sizeof(out->reason), "no Metal GPU device available");
            return;
        }
        int maxMSAA = 1;
        if ([dev supportsTextureSampleCount:8]) {
            maxMSAA = 8;
        } else if ([dev supportsTextureSampleCount:4]) {
            maxMSAA = 4;
        } else if ([dev supportsTextureSampleCount:2]) {
            maxMSAA = 2;
        }
        int prefMSAA = maxMSAA >= 4 ? 4 : maxMSAA;
        out->available = 1;
        out->max_msaa = maxMSAA;
        const char *name = dev.name ? [dev.name UTF8String] : "Apple Metal GPU";
        copy_cstr(out->device_name, sizeof(out->device_name), name);
        snprintf(out->driver_info, sizeof(out->driver_info),
                 "Apple Metal (%dx MSAA, unified=%s)",
                 prefMSAA, dev.hasUnifiedMemory ? "yes" : "no");
    }
}

NPMetalContext *np_metal_create(int preferred_msaa, char *err_buf, size_t err_cap) {
    @autoreleasepool {
        id<MTLDevice> dev = MTLCreateSystemDefaultDevice();
        if (!dev) {
            copy_cstr(err_buf, err_cap, "MTLCreateSystemDefaultDevice returned nil");
            return NULL;
        }
        id<MTLCommandQueue> queue = [dev newCommandQueue];
        if (!queue) {
            copy_cstr(err_buf, err_cap, "failed to create MTLCommandQueue");
            return NULL;
        }

        int msaa = resolve_msaa_samples(dev, preferred_msaa);

        NSError *nsErr = nil;
        id<MTLLibrary> lib = [dev newLibraryWithSource:kNPBlitMSLSource options:nil error:&nsErr];
        if (!lib) {
            copy_cstr(err_buf, err_cap, nsErr ? [[nsErr localizedDescription] UTF8String] : "MSL compile failed");
            return NULL;
        }
        id<MTLFunction> vs = [lib newFunctionWithName:@"np_blit_vs"];
        id<MTLFunction> fs = [lib newFunctionWithName:@"np_blit_fs"];
        if (!vs || !fs) {
            copy_cstr(err_buf, err_cap, "failed to resolve Metal blit shaders");
            return NULL;
        }

        MTLRenderPipelineDescriptor *pdesc = [[MTLRenderPipelineDescriptor alloc] init];
        pdesc.vertexFunction = vs;
        pdesc.fragmentFunction = fs;
        pdesc.rasterSampleCount = (NSUInteger)msaa;
        pdesc.colorAttachments[0].pixelFormat = MTLPixelFormatRGBA8Unorm;
        pdesc.depthAttachmentPixelFormat = MTLPixelFormatDepth32Float;

        id<MTLRenderPipelineState> pso = [dev newRenderPipelineStateWithDescriptor:pdesc error:&nsErr];
        if (!pso) {
            copy_cstr(err_buf, err_cap, nsErr ? [[nsErr localizedDescription] UTF8String] : "PSO creation failed");
            return NULL;
        }

        MTLDepthStencilDescriptor *ddesc = [[MTLDepthStencilDescriptor alloc] init];
        ddesc.depthCompareFunction = MTLCompareFunctionAlways;
        ddesc.depthWriteEnabled = NO;
        id<MTLDepthStencilState> dss = [dev newDepthStencilStateWithDescriptor:ddesc];

        MTLSamplerDescriptor *sdesc = [[MTLSamplerDescriptor alloc] init];
        sdesc.minFilter = MTLSamplerMinFilterNearest;
        sdesc.magFilter = MTLSamplerMagFilterNearest;
        sdesc.sAddressMode = MTLSamplerAddressModeClampToEdge;
        sdesc.tAddressMode = MTLSamplerAddressModeClampToEdge;
        id<MTLSamplerState> samp = [dev newSamplerStateWithDescriptor:sdesc];

        NPMetalContextObj *ctx = [[NPMetalContextObj alloc] init];
        if (!ctx) {
            copy_cstr(err_buf, err_cap, "out of memory allocating NPMetalContextObj");
            return NULL;
        }
        ctx->device = dev;
        ctx->queue = queue;
        ctx->blitPipeline = pso;
        ctx->depthState = dss;
        ctx->sampler = samp;
        ctx->msaa = msaa;

        const char *name = dev.name ? [dev.name UTF8String] : "Apple Metal GPU";
        copy_cstr(ctx->deviceName, sizeof(ctx->deviceName), name);
        snprintf(ctx->driverInfo, sizeof(ctx->driverInfo),
                 "Apple Metal (%dx MSAA, unified=%s)",
                 msaa, dev.hasUnifiedMemory ? "yes" : "no");
        return (__bridge_retained NPMetalContext *)ctx;
    }
}

void np_metal_info(NPMetalContext *handle, char *device_buf, size_t device_cap,
                   char *driver_buf, size_t driver_cap, int *out_msaa) {
    if (!handle) {
        return;
    }
    NPMetalContextObj *ctx = (__bridge NPMetalContextObj *)handle;
    copy_cstr(device_buf, device_cap, ctx->deviceName);
    copy_cstr(driver_buf, driver_cap, ctx->driverInfo);
    if (out_msaa) {
        *out_msaa = ctx->msaa;
    }
}

static int ensure_targets(NPMetalContextObj *ctx, int width, int height, char *err_buf, size_t err_cap) {
    if (ctx->width == width && ctx->height == height &&
        ctx->msaaColorTex && ctx->msaaDepthTex && ctx->resolveTex && ctx->uploadTex) {
        return 0;
    }

    ctx->msaaColorTex = nil;
    ctx->msaaDepthTex = nil;
    ctx->resolveTex = nil;
    ctx->uploadTex = nil;
    ctx->width = 0;
    ctx->height = 0;

    MTLTextureDescriptor *colorDesc =
        [MTLTextureDescriptor texture2DDescriptorWithPixelFormat:MTLPixelFormatRGBA8Unorm
                                                           width:(NSUInteger)width
                                                          height:(NSUInteger)height
                                                       mipmapped:NO];
    if (ctx->msaa > 1) {
        colorDesc.textureType = MTLTextureType2DMultisample;
        colorDesc.sampleCount = (NSUInteger)ctx->msaa;
        colorDesc.storageMode = MTLStorageModePrivate;
    } else {
        colorDesc.textureType = MTLTextureType2D;
        colorDesc.sampleCount = 1;
        colorDesc.storageMode = ctx->device.hasUnifiedMemory ? MTLStorageModeShared : MTLStorageModeManaged;
    }
    colorDesc.usage = MTLTextureUsageRenderTarget;

    MTLTextureDescriptor *depthDesc =
        [MTLTextureDescriptor texture2DDescriptorWithPixelFormat:MTLPixelFormatDepth32Float
                                                           width:(NSUInteger)width
                                                          height:(NSUInteger)height
                                                       mipmapped:NO];
    depthDesc.textureType = ctx->msaa > 1 ? MTLTextureType2DMultisample : MTLTextureType2D;
    depthDesc.sampleCount = (NSUInteger)ctx->msaa;
    depthDesc.storageMode = MTLStorageModePrivate;
    depthDesc.usage = MTLTextureUsageRenderTarget;

    MTLTextureDescriptor *resolveDesc =
        [MTLTextureDescriptor texture2DDescriptorWithPixelFormat:MTLPixelFormatRGBA8Unorm
                                                           width:(NSUInteger)width
                                                          height:(NSUInteger)height
                                                       mipmapped:NO];
    resolveDesc.textureType = MTLTextureType2D;
    resolveDesc.sampleCount = 1;
    resolveDesc.storageMode = ctx->device.hasUnifiedMemory ? MTLStorageModeShared : MTLStorageModeManaged;
    resolveDesc.usage = MTLTextureUsageRenderTarget | MTLTextureUsageShaderRead;

    MTLTextureDescriptor *uploadDesc =
        [MTLTextureDescriptor texture2DDescriptorWithPixelFormat:MTLPixelFormatRGBA8Unorm
                                                           width:(NSUInteger)width
                                                          height:(NSUInteger)height
                                                       mipmapped:NO];
    uploadDesc.textureType = MTLTextureType2D;
    uploadDesc.sampleCount = 1;
    uploadDesc.storageMode = ctx->device.hasUnifiedMemory ? MTLStorageModeShared : MTLStorageModeManaged;
    uploadDesc.usage = MTLTextureUsageShaderRead;

    ctx->msaaColorTex = [ctx->device newTextureWithDescriptor:colorDesc];
    ctx->msaaDepthTex = [ctx->device newTextureWithDescriptor:depthDesc];
    ctx->resolveTex = [ctx->device newTextureWithDescriptor:resolveDesc];
    ctx->uploadTex = [ctx->device newTextureWithDescriptor:uploadDesc];
    if (!ctx->msaaColorTex || !ctx->msaaDepthTex || !ctx->resolveTex || !ctx->uploadTex) {
        ctx->msaaColorTex = nil;
        ctx->msaaDepthTex = nil;
        ctx->resolveTex = nil;
        ctx->uploadTex = nil;
        copy_cstr(err_buf, err_cap, "failed to allocate Metal offscreen render targets");
        return -1;
    }
    ctx->width = width;
    ctx->height = height;
    return 0;
}

int np_metal_render_frame(NPMetalContext *handle, int width, int height,
                          const float clear_rgba[4], const uint8_t *src_rgba,
                          uint8_t *dst_rgba, char *err_buf, size_t err_cap) {
    if (!handle || width < 1 || height < 1 || !dst_rgba) {
        copy_cstr(err_buf, err_cap, "invalid arguments to np_metal_render_frame");
        return -1;
    }
    @autoreleasepool {
        NPMetalContextObj *ctx = (__bridge NPMetalContextObj *)handle;
        if (ensure_targets(ctx, width, height, err_buf, err_cap) != 0) {
            return -1;
        }

        NSUInteger bytesPerRow = (NSUInteger)width * 4;
        MTLRegion region = MTLRegionMake2D(0, 0, (NSUInteger)width, (NSUInteger)height);

        if (src_rgba) {
            [ctx->uploadTex replaceRegion:region mipmapLevel:0 withBytes:src_rgba bytesPerRow:bytesPerRow];
        }

        id<MTLCommandBuffer> cmdBuf = [ctx->queue commandBuffer];
        if (!cmdBuf) {
            copy_cstr(err_buf, err_cap, "failed to create MTLCommandBuffer");
            return -1;
        }

        MTLRenderPassDescriptor *pass = [MTLRenderPassDescriptor renderPassDescriptor];
        pass.colorAttachments[0].loadAction = MTLLoadActionClear;
        pass.colorAttachments[0].clearColor = MTLClearColorMake(
            clear_rgba ? clear_rgba[0] : 0.0,
            clear_rgba ? clear_rgba[1] : 0.0,
            clear_rgba ? clear_rgba[2] : 0.0,
            clear_rgba ? clear_rgba[3] : 1.0);

        id<MTLTexture> readbackTex = ctx->resolveTex;
        if (ctx->msaa > 1) {
            pass.colorAttachments[0].texture = ctx->msaaColorTex;
            pass.colorAttachments[0].resolveTexture = ctx->resolveTex;
            pass.colorAttachments[0].storeAction = MTLStoreActionMultisampleResolve;
        } else {
            pass.colorAttachments[0].texture = ctx->resolveTex;
            pass.colorAttachments[0].storeAction = MTLStoreActionStore;
        }

        pass.depthAttachment.texture = ctx->msaaDepthTex;
        pass.depthAttachment.loadAction = MTLLoadActionClear;
        pass.depthAttachment.clearDepth = 1.0;
        pass.depthAttachment.storeAction = MTLStoreActionDontCare;

        id<MTLRenderCommandEncoder> enc = [cmdBuf renderCommandEncoderWithDescriptor:pass];
        if (!enc) {
            copy_cstr(err_buf, err_cap, "failed to create MTLRenderCommandEncoder");
            return -1;
        }
        if (src_rgba && ctx->blitPipeline) {
            [enc setRenderPipelineState:ctx->blitPipeline];
            if (ctx->depthState) {
                [enc setDepthStencilState:ctx->depthState];
            }
            [enc setFragmentTexture:ctx->uploadTex atIndex:0];
            if (ctx->sampler) {
                [enc setFragmentSamplerState:ctx->sampler atIndex:0];
            }
            [enc drawPrimitives:MTLPrimitiveTypeTriangle vertexStart:0 vertexCount:3];
        }
        [enc endEncoding];

#if TARGET_OS_OSX
        if (readbackTex.storageMode == MTLStorageModeManaged) {
            id<MTLBlitCommandEncoder> blit = [cmdBuf blitCommandEncoder];
            if (blit) {
                [blit synchronizeResource:readbackTex];
                [blit endEncoding];
            }
        }
#endif

        [cmdBuf commit];
        [cmdBuf waitUntilCompleted];
        if (cmdBuf.status != MTLCommandBufferStatusCompleted) {
            NSError *cerr = cmdBuf.error;
            copy_cstr(err_buf, err_cap, cerr ? [[cerr localizedDescription] UTF8String] : "Metal command buffer failed");
            return -1;
        }

        [readbackTex getBytes:dst_rgba bytesPerRow:bytesPerRow fromRegion:region mipmapLevel:0];
        return 0;
    }
}

void np_metal_destroy(NPMetalContext *handle) {
    if (!handle) {
        return;
    }
    @autoreleasepool {
        NPMetalContextObj *ctx = (__bridge_transfer NPMetalContextObj *)handle;
        ctx->uploadTex = nil;
        ctx->resolveTex = nil;
        ctx->msaaDepthTex = nil;
        ctx->msaaColorTex = nil;
        ctx->sampler = nil;
        ctx->depthState = nil;
        ctx->blitPipeline = nil;
        ctx->queue = nil;
        ctx->device = nil;
        ctx = nil;
    }
}
