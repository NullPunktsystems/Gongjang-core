//go:build darwin && cgo

#import <Cocoa/Cocoa.h>
#import <UniformTypeIdentifiers/UniformTypeIdentifiers.h>
#include <dispatch/dispatch.h>
#include <stdio.h>
#include <string.h>

#include "filedialog_darwin_bridge.h"

static void run_on_main_sync(void (^block)(void)) {
    if ([NSThread isMainThread]) {
        block();
    } else {
        dispatch_sync(dispatch_get_main_queue(), block);
    }
}

static void apply_allowed_extensions(NSSavePanel *panel, const char *exts_csv) {
    if (!panel || !exts_csv || exts_csv[0] == '\0') {
        return;
    }
    NSString *csv = [NSString stringWithUTF8String:exts_csv];
    if (!csv || csv.length == 0) {
        return;
    }
    NSArray<NSString *> *parts = [csv componentsSeparatedByString:@","];
    NSMutableArray<NSString *> *cleanExts = [NSMutableArray arrayWithCapacity:parts.count];
    for (NSString *raw in parts) {
        NSString *ext = [raw stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceAndNewlineCharacterSet]];
        if (ext.length > 0) {
            [cleanExts addObject:ext];
        }
    }
    if (cleanExts.count == 0) {
        return;
    }
    if (@available(macOS 11.0, *)) {
        NSMutableArray<UTType *> *types = [NSMutableArray arrayWithCapacity:cleanExts.count];
        for (NSString *ext in cleanExts) {
            UTType *ut = [UTType typeWithFilenameExtension:ext];
            if (ut) {
                [types addObject:ut];
            }
        }
        if (types.count > 0) {
            panel.allowedContentTypes = types;
            panel.allowsOtherFileTypes = YES;
        }
    } else {
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
        panel.allowedFileTypes = cleanExts;
        panel.allowsOtherFileTypes = YES;
#pragma clang diagnostic pop
    }
}

int np_mac_open_panel(const char *title, const char *exts_csv,
                      char *out_path, size_t out_cap) {
    if (!out_path || out_cap == 0) {
        return -1;
    }
    out_path[0] = '\0';
    __block int status = -1;

    run_on_main_sync(^{
        @autoreleasepool {
            [NSApplication sharedApplication];
            NSOpenPanel *panel = [NSOpenPanel openPanel];
            if (!panel) {
                status = -1;
                return;
            }
            if (title && title[0] != '\0') {
                panel.title = [NSString stringWithUTF8String:title];
            }
            panel.canChooseFiles = YES;
            panel.canChooseDirectories = NO;
            panel.allowsMultipleSelection = NO;
            panel.resolvesAliases = YES;
            apply_allowed_extensions(panel, exts_csv);

            NSModalResponse resp = [panel runModal];
            if (resp == NSModalResponseOK) {
                NSURL *url = panel.URL;
                const char *path = url ? [url.path UTF8String] : NULL;
                if (path && path[0] != '\0') {
                    snprintf(out_path, out_cap, "%s", path);
                    status = 1;
                } else {
                    status = 0;
                }
            } else {
                status = 0;
            }
        }
    });
    return status;
}

int np_mac_save_panel(const char *title, const char *default_name,
                      const char *exts_csv, char *out_path, size_t out_cap) {
    if (!out_path || out_cap == 0) {
        return -1;
    }
    out_path[0] = '\0';
    __block int status = -1;

    run_on_main_sync(^{
        @autoreleasepool {
            [NSApplication sharedApplication];
            NSSavePanel *panel = [NSSavePanel savePanel];
            if (!panel) {
                status = -1;
                return;
            }
            if (title && title[0] != '\0') {
                panel.title = [NSString stringWithUTF8String:title];
            }
            if (default_name && default_name[0] != '\0') {
                panel.nameFieldStringValue = [NSString stringWithUTF8String:default_name];
            }
            panel.canCreateDirectories = YES;
            apply_allowed_extensions(panel, exts_csv);

            NSModalResponse resp = [panel runModal];
            if (resp == NSModalResponseOK) {
                NSURL *url = panel.URL;
                const char *path = url ? [url.path UTF8String] : NULL;
                if (path && path[0] != '\0') {
                    snprintf(out_path, out_cap, "%s", path);
                    status = 1;
                } else {
                    status = 0;
                }
            } else {
                status = 0;
            }
        }
    });
    return status;
}
