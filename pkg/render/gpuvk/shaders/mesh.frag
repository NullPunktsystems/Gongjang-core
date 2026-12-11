#version 450

layout(push_constant) uniform MeshPC {
    mat4  mvp;
    vec4  eyePos;        // xyz = camera eye, w = groundZ
    vec4  slicePlane;    // xyz = normal, w = d
    vec4  overrideColor; // used for wireframe HLR pass
    ivec4 flags;         // x=sliceEnabled, y=colormapID (1..4), z=modeOverride (1=solidWire, 2=cadEdges), w=darkTheme (1=dark, 0=light)
} pc;

layout(location = 0) in vec3  vWorldPos;
layout(location = 1) in vec3  vNormal;
layout(location = 2) in vec4  vColor;
layout(location = 3) in vec4  vMat; // (metallic, roughness, specBoost, scalarT)
layout(location = 4) in vec4  vRim; // (rimR, rimG, rimB, rimStrength)
layout(location = 5) in float vClipDist;

layout(location = 0) out vec4 outColor;

struct DecalProj {
    vec4  anchorAndOp; // xyz = anchorCAD, w = opacity
    vec4  sizeAndRot;  // x = widthM, y = heightM, z = cos(rot), w = sin(rot)
    vec4  uvRect;      // x = u0, y = v0, z = uScale, w = vScale
    ivec4 flags;       // x = surfaceType (1=fuseSide,2=tailFin,3=wingUpper,4=wingLower), y = mirrorLR, z = active, w = pad
};

layout(set = 0, binding = 0, std140) uniform DecalUBO {
    ivec4     header; // x = count (0..4)
    vec4      bboxMin;
    vec4      bboxMax;
    DecalProj decals[4];
} uDecals;

layout(set = 0, binding = 1) uniform sampler2D uDecalAtlas;

// Per-fragment planar decal projection matching pkg/livery/project.go at full native atlas sharpness.
// roleClass: 0 = unspecified, 1 = fuselage/radome/aft_deck/canopy, 2 = wing/lerx/hstab, 3 = vstab/vtail, 4 = cockpit interior.
void applyGPUDecals(vec3 pos, vec3 Ngeom, int roleClass, inout vec3 baseLinear, inout float metallic, inout float roughness) {
    int n = min(uDecals.header.x, 4);
    if (n <= 0 || roleClass == 4) {
        return;
    }
    vec3 bboxSpan = uDecals.bboxMax.xyz - uDecals.bboxMin.xyz;
    for (int i = 0; i < 4; i++) {
        if (i >= n) {
            break;
        }
        DecalProj d = uDecals.decals[i];
        if (d.flags.z == 0) {
            continue;
        }
        float w = d.sizeAndRot.x;
        float h = d.sizeAndRot.y;
        if (w <= 1e-4 || h <= 1e-4) {
            continue;
        }
        int surf = d.flags.x;
        bool mirrorLR = (d.flags.y != 0);
        vec3 anchor = d.anchorAndOp.xyz;
        float du = 0.0;
        float dv = 0.0;

        if (surf == 1) {
            // SurfaceFuselageSide
            if (roleClass != 0 && roleClass != 1) {
                continue;
            }
            if (abs(Ngeom.y) < 0.22) {
                continue;
            }
            if (!mirrorLR) {
                if (anchor.y >= 0.0 && Ngeom.y < 0.0) continue;
                if (anchor.y < 0.0 && Ngeom.y > 0.0) continue;
            }
            float dx = pos.x - anchor.x;
            du = (Ngeom.y > 0.0) ? -dx : dx;
            dv = -(pos.z - anchor.z);
        } else if (surf == 2) {
            // SurfaceTailFin
            bool isTail = (roleClass == 3);
            if (!isTail && bboxSpan.x > 1e-3 && bboxSpan.z > 1e-3) {
                float xFrac = (pos.x - uDecals.bboxMin.x) / bboxSpan.x;
                float zFrac = (pos.z - uDecals.bboxMin.z) / bboxSpan.z;
                if (xFrac > 0.60 && zFrac > 0.45) {
                    isTail = true;
                }
            }
            if (!isTail) {
                continue;
            }
            if (abs(Ngeom.y) < 0.20) {
                continue;
            }
            if (!mirrorLR) {
                if (anchor.y >= 0.0 && Ngeom.y < 0.0) continue;
                if (anchor.y < 0.0 && Ngeom.y > 0.0) continue;
            }
            float dx = pos.x - anchor.x;
            du = (Ngeom.y > 0.0) ? -dx : dx;
            dv = -(pos.z - anchor.z);
        } else if (surf == 3) {
            // SurfaceWingUpper
            if (Ngeom.z < 0.30) {
                continue;
            }
            if (roleClass != 0 && roleClass != 2) {
                continue;
            }
            float targetY = anchor.y;
            if (mirrorLR) {
                targetY = (pos.y < 0.0) ? -abs(anchor.y) : abs(anchor.y);
            }
            du = pos.y - targetY;
            if (mirrorLR && pos.y < 0.0) {
                du = -du;
            }
            dv = pos.x - anchor.x;
        } else if (surf == 4) {
            // SurfaceWingLower
            if (Ngeom.z > -0.30) {
                continue;
            }
            if (roleClass != 0 && roleClass != 2) {
                continue;
            }
            float targetY = anchor.y;
            if (mirrorLR) {
                targetY = (pos.y < 0.0) ? -abs(anchor.y) : abs(anchor.y);
            }
            du = pos.y - targetY;
            if (mirrorLR && pos.y < 0.0) {
                du = -du;
            }
            dv = pos.x - anchor.x;
        } else {
            continue;
        }

        float c = d.sizeAndRot.z;
        float s = d.sizeAndRot.w;
        float ru = du * c - dv * s;
        float rv = du * s + dv * c;
        float u = ru / w + 0.5;
        float v = rv / h + 0.5;
        if (u < 0.0 || u > 1.0 || v < 0.0 || v > 1.0) {
            continue;
        }

        vec2 atlasUV = d.uvRect.xy + vec2(u, v) * d.uvRect.zw;
        vec4 tex = texture(uDecalAtlas, atlasUV);
        float op = (d.anchorAndOp.w > 0.0) ? d.anchorAndOp.w : 1.0;
        float alpha = clamp(tex.a * op, 0.0, 1.0);
        if (alpha <= 0.01) {
            continue;
        }
        // Texture stores premultiplied sRGB from Go image.RGBA; unpremultiply after bilinear filter.
        vec3 decalSrgb = clamp(tex.rgb / max(tex.a, 1e-4), 0.0, 1.0);
        vec3 decalLin  = pow(decalSrgb, vec3(2.2));
        baseLinear = mix(baseLinear, decalLin, alpha);
        metallic   = mix(metallic, 0.12, alpha);
        roughness  = mix(roughness, 0.42, alpha);
    }
}

vec3 evalViridis(float t) {
    t = clamp(t, 0.0, 1.0);
    const vec3 c0 = vec3(0.267, 0.005, 0.329);
    const vec3 c1 = vec3(0.229, 0.322, 0.546);
    const vec3 c2 = vec3(0.128, 0.567, 0.551);
    const vec3 c3 = vec3(0.369, 0.789, 0.383);
    const vec3 c4 = vec3(0.993, 0.906, 0.144);
    if (t < 0.25) return mix(c0, c1, t * 4.0);
    if (t < 0.50) return mix(c1, c2, (t - 0.25) * 4.0);
    if (t < 0.75) return mix(c2, c3, (t - 0.50) * 4.0);
    return mix(c3, c4, (t - 0.75) * 4.0);
}

vec3 evalTurbo(float t) {
    t = clamp(t, 0.0, 1.0);
    const vec3 c0 = vec3(0.190, 0.072, 0.232);
    const vec3 c1 = vec3(0.158, 0.459, 0.935);
    const vec3 c2 = vec3(0.105, 0.808, 0.690);
    const vec3 c3 = vec3(0.643, 0.969, 0.235);
    const vec3 c4 = vec3(0.988, 0.525, 0.145);
    const vec3 c5 = vec3(0.480, 0.016, 0.012);
    if (t < 0.20) return mix(c0, c1, t * 5.0);
    if (t < 0.40) return mix(c1, c2, (t - 0.20) * 5.0);
    if (t < 0.60) return mix(c2, c3, (t - 0.40) * 5.0);
    if (t < 0.80) return mix(c3, c4, (t - 0.60) * 5.0);
    return mix(c4, c5, (t - 0.80) * 5.0);
}

vec3 evalCoolwarm(float t) {
    t = clamp(t, 0.0, 1.0);
    const vec3 c0 = vec3(0.230, 0.299, 0.754);
    const vec3 c1 = vec3(0.553, 0.690, 0.996);
    const vec3 c2 = vec3(0.865, 0.865, 0.865);
    const vec3 c3 = vec3(0.957, 0.604, 0.482);
    const vec3 c4 = vec3(0.706, 0.016, 0.150);
    if (t < 0.25) return mix(c0, c1, t * 4.0);
    if (t < 0.50) return mix(c1, c2, (t - 0.25) * 4.0);
    if (t < 0.75) return mix(c2, c3, (t - 0.50) * 4.0);
    return mix(c3, c4, (t - 0.75) * 4.0);
}

vec3 evalInferno(float t) {
    t = clamp(t, 0.0, 1.0);
    const vec3 c0 = vec3(0.001, 0.000, 0.014);
    const vec3 c1 = vec3(0.341, 0.062, 0.429);
    const vec3 c2 = vec3(0.735, 0.216, 0.330);
    const vec3 c3 = vec3(0.978, 0.557, 0.035);
    const vec3 c4 = vec3(0.988, 0.998, 0.645);
    if (t < 0.25) return mix(c0, c1, t * 4.0);
    if (t < 0.50) return mix(c1, c2, (t - 0.25) * 4.0);
    if (t < 0.75) return mix(c2, c3, (t - 0.50) * 4.0);
    return mix(c3, c4, (t - 0.75) * 4.0);
}

vec3 evalColormap(int id, float t) {
    if (id == 2) return evalTurbo(t);
    if (id == 3) return evalCoolwarm(t);
    if (id == 4) return evalInferno(t);
    return evalViridis(t);
}

float hash31(vec3 p) {
    p = fract(p * vec3(0.1031, 0.1030, 0.0973));
    p += dot(p, p.yxz + 33.33);
    return fract((p.x + p.y) * p.z);
}

float valueNoise3D(vec3 p) {
    vec3 i = floor(p);
    vec3 f = fract(p);
    f = f * f * (3.0 - 2.0 * f);
    float n000 = hash31(i + vec3(0.0, 0.0, 0.0));
    float n100 = hash31(i + vec3(1.0, 0.0, 0.0));
    float n010 = hash31(i + vec3(0.0, 1.0, 0.0));
    float n110 = hash31(i + vec3(1.0, 1.0, 0.0));
    float n001 = hash31(i + vec3(0.0, 0.0, 1.0));
    float n101 = hash31(i + vec3(1.0, 0.0, 1.0));
    float n011 = hash31(i + vec3(0.0, 1.0, 1.0));
    float n111 = hash31(i + vec3(1.0, 1.0, 1.0));
    float nx00 = mix(n000, n100, f.x);
    float nx10 = mix(n010, n110, f.x);
    float nx01 = mix(n001, n101, f.x);
    float nx11 = mix(n011, n111, f.x);
    return mix(mix(nx00, nx10, f.y), mix(nx01, nx11, f.y), f.z);
}

// Anti-aliased 2D aerospace staggered running-bond panel seam, dual-bevel normal slope,
// and close-range countersunk fastener/rivet radial dimple normal perturbation.
// Returns (seamMask, rivetMask, bevelSlopeX, bevelSlopeY) and outputs per-sheet tonal hash.
vec4 evalPanelPlane(vec2 uv, out float cellHash) {
    // Compute derivatives from continuous unstaggered UV so fwidth never spikes at bay boundaries.
    vec2 fw = max(fwidth(uv), vec2(1e-4));
    float maxFw = max(fw.x, fw.y);

    // Deterministic running-bond stagger of transverse seams per longitudinal structural bay.
    float rowIdx = floor(uv.y);
    float rowRand = fract(sin(rowIdx * 127.1 + 311.7) * 43758.5453);
    float stagger = mix(0.24, 0.76, rowRand);
    float uStag = uv.x + stagger;

    vec2 cellID = vec2(floor(uStag), rowIdx);
    cellHash = fract(sin(dot(cellID, vec2(127.1, 311.7))) * 43758.5453) * 2.0 - 1.0;

    // Signed distance to nearest staggered transverse (x) and longitudinal (y) seam in [-0.5, 0.5].
    vec2 d = vec2(fract(uStag - 0.5) - 0.5, fract(uv.y - 0.5) - 0.5);
    vec2 distToEdge = abs(d);

    const float seamW = 0.0044;
    vec2 aa = max(fw * 1.05, vec2(seamW * 0.48));
    vec2 lineMask = 1.0 - smoothstep(vec2(seamW * 0.24), vec2(seamW * 0.24) + aa, distToEdge);
    float distFade = 1.0 - smoothstep(0.11, 0.28, maxFw);
    float seam = max(lineMask.x, lineMask.y) * distFade;

    // Dual-bevel V-groove normal slope: sharp left-lip downward bevel & right-lip upward bevel
    // around the recessed gap floor, smoothly fading via fwidth() at far distances (zero shimmer).
    float bevelFade = 1.0 - smoothstep(0.055, 0.16, maxFw);
    const float bevelW = 0.024;
    vec2 bOut = 1.0 - smoothstep(vec2(seamW * 0.75), vec2(bevelW) + aa, distToEdge);
    vec2 bIn  = smoothstep(vec2(seamW * 0.20), vec2(seamW * 1.10) + fw * 0.45, distToEdge);
    vec2 bevel = -sign(d) * bOut * bIn * bevelFade;

    // Close-range countersunk fastener/rivet rows with radial dimple normal perturbation
    // so rivets catch crisp studio specular crescents when zoomed in.
    float rivetFade = 1.0 - smoothstep(0.018, 0.058, maxFw);
    float rivet = 0.0;
    if (rivetFade > 0.001) {
        vec2 cell = vec2(fract(uStag), fract(uv.y));
        const float edgeOff = 0.042;
        const float pitch = 10.0;

        // Rivets along X-parallel longitudinal seams (near cell.y = edgeOff or 1 - edgeOff)
        float dyA = cell.y - edgeOff;
        float dyB = cell.y - (1.0 - edgeOff);
        float dyRow = (abs(dyA) < abs(dyB)) ? dyA : dyB;
        float dxDot = (fract(cell.x * pitch) - 0.5) / pitch;
        vec2 rVec1 = vec2(dxDot, dyRow);
        float r1 = length(rVec1);

        // Rivets along Y-parallel staggered transverse seams (near cell.x = edgeOff or 1 - edgeOff)
        float dxA = cell.x - edgeOff;
        float dxB = cell.x - (1.0 - edgeOff);
        float dxRow = (abs(dxA) < abs(dxB)) ? dxA : dxB;
        float dyDot = (fract(cell.y * pitch) - 0.5) / pitch;
        vec2 rVec2 = vec2(dxRow, dyDot);
        float r2 = length(rVec2);

        vec2 rVec = (r1 < r2) ? rVec1 : rVec2;
        float rDist = min(r1, r2);
        const float rRad = 0.0095;
        float rAA = max(maxFw * 0.85, 0.0028);
        rivet = (1.0 - smoothstep(rRad * 0.72, rRad + rAA, rDist)) * rivetFade;

        // Radial countersink dimple slope: tilts normal inward toward rivet center
        if (rDist > 1e-5 && rDist < rRad + rAA) {
            float rimProfile = smoothstep(0.0, rRad * 0.42, rDist)
                             * (1.0 - smoothstep(rRad * 0.55, rRad + rAA, rDist));
            bevel += -(rVec / rDist) * rimProfile * rivetFade * 0.92;
        }
    }
    return vec4(seam, rivet, bevel.x, bevel.y);
}

// Tri-planar staggered aerospace panel seams, countersunk rivet rows, tangent-projected
// dual-bevel normal perturbation, and aligned per-panel tonal hash.
vec2 evalTriplanarPanels(vec3 pos, vec3 N, out vec3 bevelPerturb, out float panelHash) {
    vec3 p = pos / vec3(1.15, 1.05, 0.85);
    vec3 w = pow(abs(N), vec3(4.0));
    w /= (w.x + w.y + w.z + 1e-5);

    float hXY, hXZ, hYZ;
    vec4 dXY = evalPanelPlane(p.xy, hXY);
    vec4 dXZ = evalPanelPlane(p.xz, hXZ);
    vec4 dYZ = evalPanelPlane(p.yz, hYZ);

    vec3 pert = vec3(dXY.z, dXY.w, 0.0) * w.z
              + vec3(dXZ.z, 0.0, dXZ.w) * w.y
              + vec3(0.0, dYZ.z, dYZ.w) * w.x;
    bevelPerturb = pert - N * dot(pert, N);
    panelHash = hXY * w.z + hXZ * w.y + hYZ * w.x;
    return dXY.xy * w.z + dXZ.xy * w.y + dYZ.xy * w.x;
}

vec3 srgbToLinear(vec3 c) {
    return pow(max(c, vec3(0.0)), vec3(2.2));
}

vec3 linearToSrgb(vec3 c) {
    return pow(clamp(c, 0.0, 1.0), vec3(1.0 / 2.2));
}

// Balanced Narkowicz ACES filmic tone map.
vec3 acesToneMap(vec3 x) {
    const float a = 2.51;
    const float b = 0.03;
    const float c = 2.43;
    const float d = 0.59;
    const float e = 0.14;
    return clamp((x * (a * x + b)) / (x * (c * x + d) + e), 0.0, 1.0);
}

// Analytical Aerospace Studio HDRI environment reflection (linear space).
// Roughness blurs the overhead twin studio softbox key strips, warm key bank,
// cool upper hangar sky gradient, crisp horizon sheen band, and subtle warm-dark
// hangar floor bounce into a silky Flyout / EEVEE Class-A CAD reflection.
vec3 sampleEnvLinear(vec3 R, float roughness, bool isDark) {
    float up = clamp(R.z, -1.0, 1.0);
    float r2 = roughness * roughness;
    float sharpness = mix(1.0, 0.14, clamp(roughness, 0.0, 1.0));

    if (isDark) {
        vec3 nadir   = vec3(0.11, 0.125, 0.155); // soft cool-neutral studio floor bounce
        vec3 floorHi = vec3(0.22, 0.26, 0.33);
        vec3 horizon = vec3(0.24, 0.29, 0.39);
        vec3 zenith  = vec3(0.16, 0.23, 0.36);   // cool upper hangar sky
        vec3 env = (up >= 0.0) ? mix(horizon, zenith, pow(up, 0.58))
                               : mix(floorHi, nadir, pow(-up, 0.65));

        // Crisp studio cyclorama horizon sheen band + lower-wall bounce strip
        float horizBand = exp(-abs(up) * mix(14.0, 2.8, r2));
        env += vec3(0.32, 0.38, 0.48) * horizBand * (0.42 + 0.58 * sharpness);
        float lowerCyc = exp(-abs(up + 0.36) * mix(5.5, 2.0, r2));
        env += vec3(0.24, 0.29, 0.36) * lowerCyc * mix(0.88, 0.52, r2);

        // 1. Overhead twin studio softbox key strips (parallel longitudinal light bars)
        float stripZ  = smoothstep(mix(0.62, 0.20, r2), mix(0.86, 0.72, r2), R.z);
        float stripY1 = smoothstep(mix(0.16, 0.62, r2), 0.0, abs(R.y - 0.34));
        float stripY2 = smoothstep(mix(0.16, 0.62, r2), 0.0, abs(R.y + 0.34));
        float stripX  = smoothstep(mix(0.90, 0.99, r2), mix(0.45, 0.15, r2), abs(R.x));
        float twinSoftbox = (stripY1 + stripY2) * stripZ * stripX;
        env += vec3(1.55, 1.60, 1.68) * twinSoftbox * mix(1.0, 0.36, r2);

        // 2. Warm front-3/4 key studio softbox bank
        const vec3 warmKeyDir = normalize(vec3(-0.55, -0.52, 0.65));
        float warmLobe = pow(max(0.0, dot(R, warmKeyDir)), mix(34.0, 3.8, r2));
        env += vec3(1.08, 0.96, 0.80) * warmLobe * mix(0.92, 0.34, r2);

        // 3. Cool aft-3/4 rim studio strip reflection
        const vec3 coolRimDir = normalize(vec3(0.62, 0.56, 0.54));
        float coolLobe = pow(max(0.0, dot(R, coolRimDir)), mix(26.0, 3.2, r2));
        env += vec3(0.60, 0.82, 1.15) * coolLobe * mix(0.82, 0.30, r2);

        // 4. Bilateral studio cyclorama side-wall light banks for canted V-tails & fuselage flanks
        float sideBankY = smoothstep(0.35, 0.65, abs(R.y));
        float sideBankZ = smoothstep(-0.75, -0.45, R.z) * (1.0 - smoothstep(-0.02, 0.25, R.z));
        env += vec3(0.68, 0.74, 0.84) * sideBankY * sideBankZ * mix(0.96, 0.50, r2);
        return env;
    }

    // Daylight atmospheric blue sky + pale horizon + warm tarmac bounce + sun bank
    vec3 tarmac  = vec3(0.21, 0.20, 0.19);
    vec3 horizon = vec3(0.76, 0.83, 0.92);
    vec3 zenith  = vec3(0.13, 0.33, 0.66);
    vec3 env = (up >= 0.0) ? mix(horizon, zenith, pow(up, 0.55))
                           : mix(horizon * 0.55, tarmac, pow(-up, 0.48));

    float horizBand = exp(-abs(up) * mix(11.0, 2.6, r2));
    env += vec3(0.28, 0.30, 0.34) * horizBand * sharpness;

    // Twin subtle overhead sky-dome fill strips for clean metallic curvature reading
    float skyStripZ = smoothstep(mix(0.64, 0.22, r2), mix(0.88, 0.74, r2), R.z);
    float skyY1 = smoothstep(mix(0.18, 0.65, r2), 0.0, abs(R.y - 0.34));
    float skyY2 = smoothstep(mix(0.18, 0.65, r2), 0.0, abs(R.y + 0.34));
    env += vec3(0.45, 0.52, 0.62) * (skyY1 + skyY2) * skyStripZ * mix(0.85, 0.28, r2);

    const vec3 sunDir = normalize(vec3(-0.3482, 0.4477, 0.8238));
    float sun = pow(max(0.0, dot(R, sunDir)), mix(72.0, 6.5, r2));
    env += vec3(1.55, 1.42, 1.22) * sun * mix(1.0, 0.35, r2);

    const vec3 skyRimDir = normalize(vec3(0.60, -0.45, 0.66));
    float skyRim = pow(max(0.0, dot(R, skyRimDir)), mix(20.0, 3.2, r2));
    env += vec3(0.48, 0.68, 0.96) * skyRim * mix(0.58, 0.22, r2);
    return env;
}

// Cook-Torrance GGX direct specular microfacet BRDF evaluation.
vec3 evalGGXDirect(vec3 N, vec3 V, vec3 L, float ndotv, float roughness, vec3 F0) {
    float ndotl = max(0.0, dot(N, L));
    if (ndotl <= 1e-4) {
        return vec3(0.0);
    }
    vec3 H = normalize(L + V);
    float ndoth = max(0.0, dot(N, H));
    float vdoth = max(0.0, dot(V, H));

    float a  = max(roughness * roughness, 0.02);
    float a2 = a * a;
    float dDenom = ndoth * ndoth * (a2 - 1.0) + 1.0;
    float D = a2 / (3.14159265 * dDenom * dDenom);

    float k = (roughness + 1.0);
    k = (k * k) * 0.125;
    float gV = ndotv / (ndotv * (1.0 - k) + k);
    float gL = ndotl / (ndotl * (1.0 - k) + k);
    float G = gV * gL;

    vec3 F = F0 + (vec3(1.0) - F0) * pow(1.0 - vdoth, 5.0);
    vec3 spec = (D * G * F) / max(4.0 * ndotv * ndotl, 0.05);
    return min(spec, vec3(4.0)) * ndotl;
}

// Crisp Flyout-style warm amber-gold Fresnel + sharp-edge silhouette rim (#FACC15 / #F59E0B).
// Keeps flat wing/fuselage interiors clean while lighting up curved grazing silhouettes,
// leading edges, trailing edges, wingtips, and stealth chines with a crisp gold outline.
vec3 applySelectionRim(vec3 srgbCol, vec3 N, float ndotv, vec4 rim, float intensityScale) {
    if (rim.a <= 0.001) {
        return srgbCol;
    }
    float g = 1.0 - ndotv;
    float fresnelRim = smoothstep(0.60, 0.92, g) * 0.85 + pow(g, 4.2) * 0.40;
    float edgeCrease = smoothstep(0.14, 0.52, length(fwidth(N)));
    float rimMask    = clamp(max(fresnelRim, edgeCrease * 0.92), 0.0, 1.0) * intensityScale;
    vec3 amber = vec3(0.961, 0.620, 0.043); // #F59E0B
    vec3 gold  = vec3(0.980, 0.800, 0.082); // #FACC15
    vec3 rimCol = mix(amber, gold, clamp(smoothstep(0.65, 0.95, g) + edgeCrease * 0.6, 0.0, 1.0));
    if (rim.g < 0.50 || rim.b > 0.45) {
        rimCol = rim.rgb;
    }
    vec3 outCol = mix(srgbCol, rimCol, clamp(rimMask * 0.88, 0.0, 0.94)) + rimCol * (rimMask * 0.22);
    return clamp(outCol, 0.0, 1.0);
}

// SolidWorks / CATIA razor-thin dark grazing silhouette contour for curved airframe skins
// in ShadingPBRWithEdges mode (fwidth-scaled so smooth curved fuselages & nacelles get crisp ink rims).
vec3 applyCADSilhouetteContour(vec3 srgbCol, vec3 Ngeom, float ndotv, bool isDark) {
    float fwN = max(fwidth(ndotv), 0.012);
    float sil = 1.0 - smoothstep(0.055, 0.055 + clamp(fwN * 1.45, 0.038, 0.155), ndotv);
    float crease = smoothstep(0.45, 0.80, length(fwidth(Ngeom))) * 0.50;
    float inkMask = clamp(max(sil, crease), 0.0, 0.92);
    vec3 inkCol = isDark ? vec3(0.043, 0.055, 0.075) : vec3(0.067, 0.082, 0.110);
    return mix(srgbCol, inkCol, inkMask);
}

void main() {
    if (pc.flags.x != 0 && vClipDist < 0.0) {
        discard;
    }
    if (pc.flags.z == 1) {
        outColor = pc.overrideColor;
        return;
    }
    bool cadEdgesMode = (pc.flags.z == 2);
    // Special tag: soft elliptical ground contact shadow quad under aircraft
    if (vMat.x < -2.5) {
        float r2 = dot(vColor.rg, vColor.rg);
        if (r2 >= 1.0) {
            discard;
        }
        float falloff = smoothstep(1.0, 0.0, r2);
        falloff = falloff * falloff;
        outColor = vec4(0.02, 0.025, 0.035, falloff * vColor.a);
        return;
    }
    if (vMat.x < -1.5) {
        // Unlit translucent overlays (vortex sheet, Mach cone shells)
        outColor = vColor;
        return;
    }

    float nLen = length(vNormal);
    vec3 Ngeom = (nLen > 1e-5) ? (vNormal / nLen) : vec3(0.0, 0.0, 1.0);
    vec3 N = Ngeom;
    vec3 toEye = pc.eyePos.xyz - vWorldPos;
    float vLen = length(toEye);
    vec3 V = (vLen > 1e-5) ? (toEye / vLen) : vec3(0.0, 0.0, 1.0);
    float ndotv = dot(N, V);
    if (ndotv < 0.0) {
        N = -N;
        ndotv = -ndotv;
    }
    ndotv = clamp(ndotv, 0.0, 1.0);

    bool isDark = (pc.flags.w != 0);

    // 3-point aerospace studio / daylight lighting
    const vec3 L0 = vec3(-0.3482,  0.4477,  0.8238);
    const vec3 L1 = vec3( 0.7171, -0.5976, -0.3586);
    const vec3 L2 = vec3( 0.3536,  0.3536,  0.8660);

    float diff0 = max(0.0, dot(N, L0));
    float diff1 = max(0.0, dot(N, L1));
    float diff2 = max(0.0, dot(N, L2));
    float hemi  = 0.5 + 0.5 * N.z;

    vec3 hRaw = L0 + V;
    float hLen = length(hRaw);
    vec3 H = (hLen > 1e-5) ? (hRaw / hLen) : N;
    float ndoth = max(0.0, dot(N, H));

    // Contact AO + hemisphere sky visibility + subtle curvature cavity + soft hangar ground bounce
    float hAboveGround = max(0.0, vWorldPos.z - pc.eyePos.w);
    float groundProx   = 1.0 - smoothstep(0.0, 2.6, hAboveGround);
    float bellyMask    = smoothstep(0.22, -0.82, N.z);
    float contactAO    = 1.0 - 0.38 * groundProx * (0.28 + 0.72 * bellyMask);
    float curvCavity   = 1.0 - clamp(length(fwidth(N)) * 0.22, 0.0, 0.16);
    float cavityAO     = (0.78 + 0.22 * hemi) * contactAO * curvCavity;
    vec3 groundBounceCol = isDark ? vec3(0.16, 0.18, 0.22) : vec3(0.22, 0.21, 0.20);
    vec3 groundBounce    = groundBounceCol * max(0.0, -N.z) * (0.45 + 0.55 * groundProx);

    // Case 1: Smooth continuous Cp / RCS scientific colormap (ZERO weathering/panel noise!)
    if (pc.flags.y > 0) {
        vec3 raw = evalColormap(pc.flags.y, vMat.w);
        float shade = clamp(0.22 + 0.14 * hemi + 0.52 * diff0 + 0.16 * diff1 + 0.12 * diff2, 0.0, 1.0);
        float spec  = pow(ndoth, 36.0);
        float lit   = (0.54 + 0.46 * shade) * (0.90 + 0.10 * contactAO);
        vec3 col    = raw * lit + vec3(0.14) * spec;
        if (vRim.a > 0.001) {
            // Thin crisp selection rim so scientific colormap data remains pure
            float g = 1.0 - ndotv;
            float thinRim = smoothstep(0.58, 0.92, g);
            vec3 gold = vec3(0.980, 0.800, 0.082);
            col = mix(col, gold, thinRim * 0.75);
        }
        outColor = vec4(clamp(col, 0.0, 1.0), vColor.a);
        return;
    }

    // Case 2: Physically-Based Aerospace Livery (metallic >= 0.0)
    if (vMat.x >= 0.0) {
        float metallic  = clamp(vMat.x, 0.0, 1.0);
        float roughness = clamp(vMat.y, 0.08, 0.96);

        // Separate painted dielectrics / RAM (metallic < 0.25) from bare metals (metallic > 0.55)
        float metalFactor = smoothstep(0.22, 0.68, metallic);
        float ramFactor   = (1.0 - smoothstep(0.15, 0.32, metallic)) * smoothstep(0.45, 0.65, roughness);

        // Procedural tri-planar staggered aerospace panel seams, dual-bevel normals & countersunk rivets (fwidth AA)
        vec3 bevelPerturb;
        float cellRand;
        vec2 panelDR = evalTriplanarPanels(vWorldPos, N, bevelPerturb, cellRand);
        float seam  = panelDR.x;
        float rivet = panelDR.y;

        // Perturb shading normal along dual-bevel panel gaps & rivet countersinks so seams catch studio key/IBL light
        float bevelStr = mix(0.28, 0.45, metalFactor);
        vec3 Ns = normalize(N + bevelPerturb * bevelStr);
        float ndotvS = clamp(dot(Ns, V), 0.0, 1.0);
        float diff0S = max(0.0, dot(Ns, L0));
        float diff1S = max(0.0, dot(Ns, L1));
        float diff2S = max(0.0, dot(Ns, L2));
        float hemiS  = 0.5 + 0.5 * Ns.z;

        // Deterministic per-panel tonal variation aligned to staggered skin sheet cells
        float toneAmp  = mix(0.014, 0.044, metalFactor);
        toneAmp = mix(toneAmp, 0.022, ramFactor);

        vec3 baseLinear = srgbToLinear(vColor.rgb);
        baseLinear *= (1.0 + cellRand * toneAmp);

        // Material-specific surface micro-detail (anti-aliased via fwidth fade)
        if (metalFactor > 0.01) {
            // Directional brushed aluminum/titanium grain along fuselage longitudinal X
            vec2 grainUV = vec2(vWorldPos.x * 2.4, (vWorldPos.y + vWorldPos.z) * 44.0);
            float grainFw = length(fwidth(grainUV));
            float grainFade = 1.0 - smoothstep(0.18, 0.55, grainFw);
            float brush = (valueNoise3D(vec3(grainUV, 0.5)) - 0.5) * grainFade * metalFactor;
            baseLinear *= (1.0 + brush * 0.065);
            roughness = clamp(roughness + brush * 0.06 + cellRand * 0.028 * metalFactor, 0.08, 0.96);
        }
        if (ramFactor > 0.01) {
            // Fine-grain composite RAM micro-roughness (strictly matte, zero glossy stripe)
            vec3 ramCoord = vWorldPos * 18.0;
            float ramFw = length(fwidth(ramCoord));
            float ramFade = 1.0 - smoothstep(0.22, 0.65, ramFw);
            float micro = (valueNoise3D(ramCoord) - 0.5) * ramFade * ramFactor;
            roughness = clamp(roughness + micro * 0.07, 0.45, 0.96);
            baseLinear *= (1.0 + micro * 0.025);
        }

        // Apply GPU-textured planar decals (512x512 native sharpness) over PBR skin before seams/lighting
        if (uDecals.header.x > 0) {
            int roleClass = int(floor(vMat.z + 0.5));
            applyGPUDecals(vWorldPos, Ngeom, roleClass, baseLinear, metallic, roughness);
            metalFactor = smoothstep(0.22, 0.68, metallic);
            ramFactor   = (1.0 - smoothstep(0.15, 0.32, metallic)) * smoothstep(0.45, 0.65, roughness);
        }

        // Apply recessed panel gap floor & rivet countersink micro-occlusion
        float seamDark = mix(0.18, 0.30, metalFactor);
        seamDark = mix(seamDark, 0.15, ramFactor);
        float panelOcc = (1.0 - seam * seamDark) * (1.0 - rivet * 0.22);
        baseLinear *= panelOcc;
        roughness = clamp(roughness + seam * 0.20 + rivet * 0.10, 0.08, 0.96);

        // Subtle material contrast on movable control-surface assemblies (flaps, ailerons, ruddervators).
        // Physical 3D recessed hinge coves in scene.go supply real beveled specular rims & cavity shadows.
        if (vMat.w > 0.5) {
            baseLinear *= 0.94;
            roughness   = clamp(roughness + 0.045, 0.08, 0.96);
        }

        float smooth1 = 1.0 - roughness;

        // Schlick Fresnel: low dielectric F0 (0.04 for RAM/paint), tinted alloy F0 for bare metal
        vec3 F0 = mix(vec3(0.04), max(baseLinear, vec3(0.26)), metalFactor);
        float fresnelPow = pow(1.0 - ndotvS, 5.0);
        vec3 F_ibl = F0 + (max(vec3(smooth1), F0) - F0) * fresnelPow;

        // Diffuse lighting in linear space with studio wrap diffuse + bilateral lower-side softbox lights
        const float wrap = 0.28;
        const vec3 L3 = normalize(vec3(0.28, -0.88, -0.36));
        const vec3 L4 = normalize(vec3(0.28,  0.88, -0.36));
        float diff0W = max(0.0, (dot(Ns, L0) + wrap) / (1.0 + wrap));
        float diff1W = max(0.0, (dot(Ns, L1) + wrap) / (1.0 + wrap));
        float diff2W = max(0.0, (dot(Ns, L2) + wrap) / (1.0 + wrap));
        float diff3W = max(0.0, (dot(Ns, L3) + wrap) / (1.0 + wrap));
        float diff4W = max(0.0, (dot(Ns, L4) + wrap) / (1.0 + wrap));
        float kd = (1.0 - metalFactor * 0.86);
        vec3 keyCol  = isDark ? vec3(1.24, 1.19, 1.12) : vec3(1.28, 1.23, 1.14);
        vec3 fillCol = isDark ? vec3(0.46, 0.52, 0.62) : vec3(0.44, 0.52, 0.64);
        vec3 rimLCol = isDark ? vec3(0.42, 0.52, 0.66) : vec3(0.30, 0.38, 0.50);
        vec3 sideCol = isDark ? vec3(0.58, 0.64, 0.74) : vec3(0.48, 0.54, 0.64);
        vec3 ambCol  = isDark ? mix(vec3(0.115, 0.130, 0.160), vec3(0.20, 0.24, 0.30), hemiS)
                              : mix(vec3(0.16, 0.17, 0.19), vec3(0.26, 0.32, 0.42), hemiS);

        vec3 diffuse = baseLinear * kd * (ambCol + groundBounce + keyCol * diff0W * 0.84 + fillCol * diff1W * 0.42 + rimLCol * diff2W * 0.28 + sideCol * (diff3W + diff4W) * 0.48);

        // True Cook-Torrance GGX direct specular across studio overhead key, fill, rim, and lateral bounce lights
        vec3 directSpec = evalGGXDirect(Ns, V, L0, ndotvS, roughness, F0) * keyCol * 1.02
                        + evalGGXDirect(Ns, V, L1, ndotvS, roughness, F0) * fillCol * 0.55
                        + evalGGXDirect(Ns, V, L2, ndotvS, roughness, F0) * rimLCol * 0.74
                        + evalGGXDirect(Ns, V, L3, ndotvS, roughness, F0) * sideCol * 0.56
                        + evalGGXDirect(Ns, V, L4, ndotvS, roughness, F0) * sideCol * 0.56;
        // Suppress fake specular stripes on strictly matte RAM
        directSpec *= mix(1.0, 0.32, ramFactor);

        // Analytical Aerospace Studio HDRI IBL reflection along reflected vector R
        vec3 R = reflect(-V, Ns);
        vec3 envRefl = sampleEnvLinear(R, roughness, isDark);
        vec3 blurredEnv = mix(envRefl, ambCol * 1.18, roughness * roughness * 0.52);
        float envWeight = mix(0.30 * smooth1 * smooth1, 0.88 + 0.24 * smooth1, metalFactor);
        vec3 iblSpec = blurredEnv * F_ibl * envWeight * (0.68 + 0.32 * contactAO);

        // Crisp brushed-alloy grazing Fresnel highlight along metallic contours
        float metalSheen = metalFactor * smooth1 * pow(1.0 - ndotvS, 3.0) * 0.18;
        vec3 linearCol = (diffuse + directSpec + iblSpec) * cavityAO + baseLinear * metalSheen;

        // Calibrated exposure + ACES filmic tone map + sRGB encode
        float exposure = isDark ? 1.22 : 1.08;
        vec3 srgbCol = linearToSrgb(acesToneMap(linearCol * exposure));

        // SolidWorks / CATIA dark grazing silhouette contour in EDGES mode (opaque skin only)
        if (cadEdgesMode && vColor.a > 0.95) {
            srgbCol = applyCADSilhouetteContour(srgbCol, Ngeom, ndotv, isDark);
        }

        // Flyout-style crisp warm amber-gold selection silhouette rim (post-tonemap)
        srgbCol = applySelectionRim(srgbCol, N, ndotv, vRim, 1.0);

        float outAlpha = vColor.a;
        if (outAlpha < 0.25) {
            outAlpha = clamp(outAlpha + pow(1.0 - ndotv, 3.2) * 0.14, 0.0, 0.34);
        }
        outColor = vec4(clamp(srgbCol, 0.0, 1.0), outAlpha);
        return;
    }

    // Case 3a: Crystal-Clear Glossy Translucent Canopy Glass (Physical Schlick Fresnel F0=0.06 + Gold-ITO Studio HDRI)
    if (vColor.a > 0.12 && vColor.a < 0.95 && vMat.z > 1.5) {
        vec3 tintLin = srgbToLinear(vColor.rgb);
        float fresnelPow = pow(1.0 - ndotv, 4.0);
        // Physical dielectric glass Schlick Fresnel (F0 = 0.06) + subtle Gold-ITO champagne sheen
        vec3 F0_glass = mix(vec3(0.06), tintLin * vec3(0.22, 0.17, 0.08), 0.40);
        vec3 F_glass  = F0_glass + (vec3(1.0) - F0_glass) * fresnelPow;

        vec3 R = reflect(-V, N);
        vec3 studioRefl = sampleEnvLinear(R, 0.025, isDark);
        vec3 ggxSpec = evalGGXDirect(N, V, L0, ndotv, 0.04, F0_glass) * vec3(1.65, 1.55, 1.32)
                     + evalGGXDirect(N, V, L2, ndotv, 0.06, F0_glass) * vec3(1.05, 1.18, 1.42) * 0.75;

        // Clear low-absorption glass body + crisp sky/softbox Fresnel reflection + sharp specular highlights
        vec3 glassTint = tintLin * vec3(0.28, 0.22, 0.12);
        vec3 reflTerm  = studioRefl * mix(F_glass, F_glass * mix(vec3(1.0), tintLin * 1.45, 0.36), 0.52) * 1.35
                       + ggxSpec;
        vec3 glassLin  = glassTint * (0.16 + 0.24 * diff0 + 0.10 * hemi) + reflTerm;

        vec3 srgbCol = linearToSrgb(acesToneMap(glassLin * 1.18));
        if (vRim.a > 0.001 && vRim.r > 0.92 && vRim.g > 0.72 && vRim.b < 0.20) {
            srgbCol = applySelectionRim(srgbCol, N, ndotv, vRim, 1.0);
        }
        // Clear center opacity (~0.28-0.38) so ACES II ejection seat & cockpit instruments stay vividly visible,
        // rising smoothly via Schlick Fresnel F0 + (1-F0)*(1-NdotV)^4 and specular highlight energy at grazing angles.
        float fresnelScalar = 0.06 + 0.94 * fresnelPow;
        float specEnergy = clamp(dot(reflTerm, vec3(0.2126, 0.7152, 0.0722)) * 0.32, 0.0, 0.50);
        float centerAlpha = clamp(vColor.a, 0.24, 0.38);
        float outAlpha = clamp(centerAlpha + 0.52 * fresnelScalar + specEnergy, 0.24, 0.92);
        outColor = vec4(clamp(srgbCol, 0.0, 1.0), outAlpha);
        return;
    }

    // Case 3b: Class-A Studio CAD Surface, Hardware, Engine Alloys, Moving Parts, X-Ray Cutaway & Gizmo
    vec3 baseLin = srgbToLinear(vColor.rgb);
    float specMul = (vMat.z > 0.0) ? vMat.z : 1.0;
    float hwMetal = smoothstep(0.92, 1.50, specMul);
    float hwRough = clamp(mix(0.36, 0.20, hwMetal), 0.14, 0.65);
    float hwSmooth = 1.0 - hwRough;

    vec3 F0_hw = mix(vec3(0.045), max(baseLin, vec3(0.32)), hwMetal);
    vec3 F_hw  = F0_hw + (max(vec3(hwSmooth), F0_hw) - F0_hw) * pow(1.0 - ndotv, 5.0);

    vec3 R = reflect(-V, N);
    vec3 envRefl = sampleEnvLinear(R, hwRough, isDark);

    vec3 keyCol  = isDark ? vec3(1.20, 1.16, 1.10) : vec3(1.24, 1.19, 1.11);
    vec3 fillCol = isDark ? vec3(0.32, 0.37, 0.46) : vec3(0.36, 0.44, 0.56);
    vec3 rimLCol = isDark ? vec3(0.36, 0.44, 0.58) : vec3(0.26, 0.34, 0.44);
    vec3 ambCol  = isDark ? mix(vec3(0.055, 0.062, 0.078), vec3(0.16, 0.19, 0.24), hemi)
                          : mix(vec3(0.14, 0.15, 0.17), vec3(0.25, 0.31, 0.40), hemi);

    vec3 hwDiff = baseLin * (1.0 - 0.80 * hwMetal) * (ambCol + groundBounce + keyCol * diff0 * 0.84 + fillCol * diff1 * 0.36 + rimLCol * diff2 * 0.28);
    vec3 hwSpec = evalGGXDirect(N, V, L0, ndotv, hwRough, F0_hw) * keyCol * 0.86
                + evalGGXDirect(N, V, L2, ndotv, hwRough, F0_hw) * rimLCol * 0.54;
    vec3 hwIBL  = mix(envRefl, ambCol * 1.22, hwRough * hwRough * 0.50) * F_hw * mix(0.34, 0.94, hwMetal);
    vec3 hwLin  = (hwDiff + hwSpec + hwIBL) * cavityAO;

    // X-Ray ghost shell / non-selection subtle rim
    bool isSelAmber = (vRim.a > 0.90 && vRim.r > 0.92 && vRim.g > 0.72 && vRim.b < 0.20);
    if (!isSelAmber && vRim.a > 0.001) {
        hwLin += srgbToLinear(vRim.rgb) * vRim.a * pow(1.0 - ndotv, 2.8) * 0.65;
    }

    float hwExposure = isDark ? 1.20 : 1.08;
    vec3 srgbCol = linearToSrgb(acesToneMap(hwLin * hwExposure));
    if (cadEdgesMode && vColor.a > 0.95) {
        srgbCol = applyCADSilhouetteContour(srgbCol, Ngeom, ndotv, isDark);
    }
    if (isSelAmber) {
        srgbCol = applySelectionRim(srgbCol, N, ndotv, vRim, 1.0);
    }

    // For translucent X-Ray ghost skin, boost alpha along silhouette edges for studio cutaway clarity
    float outAlpha = vColor.a;
    if (outAlpha < 0.35 && vRim.a > 0.5) {
        outAlpha = clamp(outAlpha + pow(1.0 - ndotv, 2.6) * 0.46, 0.0, 0.85);
    }
    outColor = vec4(clamp(srgbCol, 0.0, 1.0), outAlpha);
}
