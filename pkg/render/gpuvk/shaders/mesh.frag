#version 450

layout(push_constant) uniform MeshPC {
    mat4  mvp;
    vec4  eyePos;        // xyz = camera eye, w = groundZ
    vec4  slicePlane;    // xyz = normal, w = d
    vec4  overrideColor; // used for wireframe HLR pass
    ivec4 flags;         // x=sliceEnabled, y=colormapID (1..4), z=modeOverride (0=studioPBR, 1=solidWire, 2=cadEdges, 3=cadShaded), w=darkTheme (1=dark, 0=light)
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

// Authentic modern aerospace monolithic composite/titanium skin bays (Have Glass V):
// Sparse flush structural station breaks — zero brick-wall plate grid or dot-matrix rivets.
vec4 evalPanelPlane(vec2 uv, out float cellHash) {
    vec2 fw = max(fwidth(uv), vec2(1e-4));
    float maxFw = max(fw.x, fw.y);

    vec2 cellID = floor(uv);
    cellHash = fract(sin(dot(cellID, vec2(127.1, 311.7))) * 43758.5453) * 2.0 - 1.0;

    vec2 d = fract(uv - 0.5) - 0.5;
    vec2 distToEdge = abs(d);

    const float seamW = 0.0014;
    vec2 aa = max(fw * 0.85, vec2(seamW * 0.45));
    vec2 lineMask = 1.0 - smoothstep(vec2(seamW * 0.24), vec2(seamW * 0.24) + aa, distToEdge);
    float distFade = 1.0 - smoothstep(0.06, 0.16, maxFw);
    float majorY = step(0.5, fract(cellID.y * 0.5 + 0.1));
    float seam = max(lineMask.x * 0.85, lineMask.y * 0.55 * majorY) * distFade;

    float bevelFade = 1.0 - smoothstep(0.035, 0.11, maxFw);
    const float bevelW = 0.0075;
    vec2 bOut = 1.0 - smoothstep(vec2(seamW * 0.6), vec2(bevelW) + aa, distToEdge);
    vec2 bIn  = smoothstep(vec2(seamW * 0.2), vec2(seamW * 0.9) + fw * 0.35, distToEdge);
    vec2 bevel = -sign(d) * bOut * bIn * bevelFade * vec2(0.85, 0.55 * majorY);

    return vec4(seam, 0.0, bevel.x, bevel.y);
}

// Tri-planar large structural skin bays (~3.8m x 3.2m x 2.6m) with subtle flush seams.
vec2 evalTriplanarPanels(vec3 pos, vec3 N, out vec3 bevelPerturb, out float panelHash) {
    vec3 p = pos / vec3(3.8, 3.2, 2.6);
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
// Roughness blurs a smooth, diffused studio overhead softdome, gentle warm key
// and cool rim lobes, soft horizon gradient, and studio floor bounce into a
// silky Class-A CAD reflection free of harsh fluorescent stripe artifacts.
vec3 sampleEnvLinear(vec3 R, float roughness, bool isDark) {
    float up = clamp(R.z, -1.0, 1.0);
    float r2 = roughness * roughness;
    float sharpness = mix(1.0, 0.14, clamp(roughness, 0.0, 1.0));
    float skyBlend = smoothstep(-0.08, 0.08, up);

    if (isDark) {
        vec3 nadir   = vec3(0.11, 0.125, 0.155); // soft cool-neutral studio floor bounce
        vec3 floorHi = vec3(0.22, 0.26, 0.33);
        vec3 horizon = vec3(0.24, 0.29, 0.39);
        vec3 zenith  = vec3(0.16, 0.23, 0.36);   // cool upper hangar sky
        vec3 upperEnv = mix(horizon, zenith, pow(max(0.0, up), 0.58));
        vec3 lowerEnv = mix(floorHi, nadir, pow(max(0.0, -up), 0.65));
        vec3 env = mix(lowerEnv, upperEnv, skyBlend);

        // Smooth cyclorama horizon gradient + soft lower-wall bounce
        float horizBand = exp(-abs(up) * mix(4.2, 1.8, r2));
        env += vec3(0.18, 0.22, 0.29) * horizBand * (0.45 + 0.35 * sharpness);
        float lowerCyc = exp(-abs(up + 0.36) * mix(3.2, 1.6, r2));
        env += vec3(0.16, 0.20, 0.26) * lowerCyc * mix(0.82, 0.48, r2);

        // 1. Broad diffused overhead studio softdome (smooth cosine lobe, zero narrow strips)
        float dome = pow(max(0.0, up), mix(2.2, 1.15, r2));
        env += vec3(0.58, 0.62, 0.68) * dome * mix(0.88, 0.48, r2);

        // 2. Gentle warm front-3/4 key studio softbox lobe
        const vec3 warmKeyDir = normalize(vec3(-0.55, -0.52, 0.65));
        float warmLobe = pow(max(0.0, dot(R, warmKeyDir)), mix(8.5, 2.4, r2));
        env += vec3(0.68, 0.62, 0.54) * warmLobe * mix(0.85, 0.38, r2);

        // 3. Gentle cool aft-3/4 rim studio dome lobe
        const vec3 coolRimDir = normalize(vec3(0.62, 0.56, 0.54));
        float coolLobe = pow(max(0.0, dot(R, coolRimDir)), mix(7.0, 2.2, r2));
        env += vec3(0.42, 0.56, 0.74) * coolLobe * mix(0.80, 0.34, r2);

        // 4. Soft bilateral cyclorama side-wall bounce for canted V-tails & fuselage flanks
        float sideFill = pow(abs(R.y), 1.6) * exp(-pow((up + 0.18) * 2.2, 2.0));
        env += vec3(0.30, 0.34, 0.40) * sideFill * mix(0.85, 0.50, r2);
        return env;
    }

    // Daylight atmospheric blue sky + smooth horizon + warm tarmac bounce + diffused sun dome
    vec3 tarmac  = vec3(0.21, 0.20, 0.19);
    vec3 horizon = vec3(0.76, 0.83, 0.92);
    vec3 zenith  = vec3(0.13, 0.33, 0.66);
    vec3 upperSky = mix(horizon, zenith, pow(max(0.0, up), 0.55));
    vec3 lowerGnd = mix(horizon * 0.62, tarmac, pow(max(0.0, -up), 0.50));
    vec3 env = mix(lowerGnd, upperSky, skyBlend);

    float horizBand = exp(-abs(up) * mix(4.0, 1.8, r2));
    env += vec3(0.16, 0.18, 0.22) * horizBand * (0.45 + 0.35 * sharpness);

    // Broad overhead sky-dome fill lobe for clean metallic curvature reading
    float skyDome = pow(max(0.0, up), mix(2.0, 1.1, r2));
    env += vec3(0.34, 0.40, 0.48) * skyDome * mix(0.80, 0.38, r2);

    const vec3 sunDir = normalize(vec3(-0.3482, 0.4477, 0.8238));
    float sun = pow(max(0.0, dot(R, sunDir)), mix(14.0, 3.2, r2));
    env += vec3(0.75, 0.69, 0.60) * sun * mix(0.92, 0.35, r2);

    const vec3 skyRimDir = normalize(vec3(0.60, -0.45, 0.66));
    float skyRim = pow(max(0.0, dot(R, skyRimDir)), mix(8.0, 2.4, r2));
    env += vec3(0.36, 0.50, 0.70) * skyRim * mix(0.62, 0.24, r2);
    return env;
}

// Cook-Torrance GGX direct specular microfacet BRDF evaluation.
vec3 evalGGXDirect(vec3 N, vec3 V, vec3 L, float ndotv, float roughness, vec3 F0) {
    float ndotl = max(0.0, dot(N, L));
    if (ndotl <= 1e-4) {
        return vec3(0.0);
    }
    vec3 hRaw = L + V;
    float hLen = length(hRaw);
    if (hLen <= 1e-5) {
        return vec3(0.0);
    }
    vec3 H = hRaw / hLen;
    float ndotvSafe = max(ndotv, 1e-4);
    float ndoth = max(0.0, dot(N, H));
    float vdoth = clamp(dot(V, H), 0.0, 1.0);

    float a  = max(roughness * roughness, 0.02);
    float a2 = a * a;
    float dDenom = ndoth * ndoth * (a2 - 1.0) + 1.0;
    float D = a2 / (3.14159265 * dDenom * dDenom);

    float k = (roughness + 1.0);
    k = (k * k) * 0.125;
    float gV = ndotvSafe / (ndotvSafe * (1.0 - k) + k);
    float gL = ndotl / (ndotl * (1.0 - k) + k);
    float G = gV * gL;

    vec3 F = F0 + (vec3(1.0) - F0) * pow(max(0.0, 1.0 - vdoth), 5.0);
    vec3 spec = (D * G * F) / max(4.0 * ndotvSafe * ndotl, 0.05);
    return min(spec, vec3(4.0)) * ndotl;
}

// Selection & warning surface rim: tight grazing silhouette contour and sharp
// crease highlight in theme accent orange (or crimson warning) with zero interior
// surface color washout.
vec3 applySelectionRim(vec3 srgbCol, vec3 N, float ndotv, vec4 rim, float intensityScale) {
    if (rim.a <= 0.001) {
        return srgbCol;
    }
    float g = clamp(1.0 - ndotv, 0.0, 1.0);
    float fresnelRim = pow(g, 4.5) * smoothstep(0.58, 0.97, g) * 0.85;
    float edgeCrease = smoothstep(0.24, 0.58, length(fwidth(N))) * 0.55;
    float rimMask    = clamp(max(fresnelRim, edgeCrease) * rim.a * intensityScale, 0.0, 0.88);
    return clamp(mix(srgbCol, rim.rgb, rimMask), 0.0, 1.0);
}

// SolidWorks / CATIA razor-thin dark grazing silhouette contour for curved airframe skins
// in ShadingCADWithEdges mode. Gated on fwidth(ndotv) so only genuine curved silhouette
// edges receive ink and flat/concave interior patches never flood-fill black.
vec3 applyCADSilhouetteContour(vec3 srgbCol, vec3 Ngeom, float ndotv, bool isDark) {
    float rawFwN  = fwidth(ndotv);
    float silGate = smoothstep(0.004, 0.020, rawFwN);
    float fwN     = max(rawFwN, 0.012);
    float sil     = (1.0 - smoothstep(0.035, 0.035 + clamp(fwN * 1.35, 0.028, 0.125), ndotv)) * silGate;
    float inkMask = clamp(sil, 0.0, 0.88);
    vec3 inkCol   = isDark ? vec3(0.043, 0.055, 0.075) : vec3(0.067, 0.082, 0.110);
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
    bool cadSolidMode = (pc.flags.z == 2 || pc.flags.z == 3);
    // Special tag: soft elliptical ground contact shadow quad under aircraft
    if (vMat.x < -2.5) {
        // Fade and discard when camera orbits underneath the ground plane so
        // the contact shadow never slices across the aircraft belly/wings.
        float above = smoothstep(0.0, 0.25, pc.eyePos.z - vWorldPos.z);
        if (above <= 0.001) {
            discard;
        }
        float r2 = dot(vColor.rg, vColor.rg);
        if (r2 >= 0.92) {
            discard;
        }
        // Smooth Gaussian radial falloff reaching 0.0 well before r = 1.0 so
        // zero hard circular rim ever appears from any viewing angle.
        float falloff = exp(-4.5 * r2) * smoothstep(0.92, 0.35, r2);
        if (falloff <= 0.001) {
            discard;
        }
        outColor = vec4(0.02, 0.025, 0.035, falloff * vColor.a * above);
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
    // Use geometric hardware triangle facing so curved concave inner walls
    // (which are wound inward and geometrically front-facing) never falsely flip
    // normal polarity or snap into dark backface shading at grazing angles.
    bool isBackface = !gl_FrontFacing;
    if (isBackface) {
        N = -N;
        Ngeom = -Ngeom;
    }
    // Guard against mismatched vertex-normal vs triangle-winding polarity on
    // pinched or thin-walled shells without snapping front-facing inner walls
    // into dark backface shading.
    if (dot(N, V) < -0.15) {
        N = -N;
        Ngeom = -Ngeom;
    }
    float ndotv = clamp(dot(N, V), 0.0, 1.0);
    bool isInteriorWall = isBackface && (vColor.a >= 0.95);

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
    if (isInteriorWall) {
        cavityAO *= 0.82;
    }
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
            // Zero yellow/gold Fresnel surface tint on selected geometry so scientific
            // colormap data remains 100% true; non-selection custom rims still apply.
            col = applySelectionRim(col, N, ndotv, vRim, 1.0);
        }
        outColor = vec4(clamp(col, 0.0, 1.0), vColor.a);
        return;
    }

    // Case 1b: CATIA V5 Full-Colored Solid CAD Mode (pc.flags.z == 2 EDGES or 3 SHADED)
    // Clean 3-light camera-space CAD rig + satin Blinn-Phong specular; zero HDRI,
    // zero metallic blackening, zero ACES black crush, ambient >= 0.28.
    if (cadSolidMode) {
        // Derive camera-space right/up continuously from pc.mvp (rows 0 & 1 of Proj*View)
        // instead of per-fragment cross(upRef, V), eliminating the circular 11.5-deg
        // lighting flip cone when viewing near top-down or bottom-up.
        vec3 rawRight = vec3(pc.mvp[0][0], pc.mvp[1][0], pc.mvp[2][0]);
        vec3 rawUp    = vec3(pc.mvp[0][1], pc.mvp[1][1], pc.mvp[2][1]);
        float rLen    = length(rawRight);
        float uLen    = length(rawUp);
        vec3 camRight = (rLen > 1e-6) ? (rawRight / rLen) : vec3(1.0, 0.0, 0.0);
        vec3 camUp    = (uLen > 1e-6) ? (rawUp / uLen) : vec3(0.0, 0.0, 1.0);
        vec3 lKey     = normalize(V * 0.62 - camRight * 0.52 + camUp * 0.58);
        vec3 lFill    = normalize(V * 0.35 + camRight * 0.72 - camUp * 0.48);

        const float cadWrap = 0.30;
        float dHead = ndotv;
        float dKey  = max(0.0, (dot(N, lKey) + cadWrap) / (1.0 + cadWrap));
        float dFill = max(0.0, (dot(N, lFill) + cadWrap) / (1.0 + cadWrap));
        float shade = 0.28 + 0.08 * hemi + 0.28 * dHead + 0.34 * dKey + 0.16 * dFill;

        vec3 hCadRaw = lKey + V;
        float hCadLen = length(hCadRaw);
        vec3 hCad = (hCadLen > 1e-5) ? (hCadRaw / hCadLen) : N;
        float ndothCad = max(0.0, dot(N, hCad));

        // Translucent CAD canopy / glass (clean tinted glass + crisp rim, no mirror bands)
        if (vColor.a > 0.12 && vColor.a < 0.95 && vMat.z > 1.5) {
            float glassSpec = pow(ndothCad, 42.0) * 0.34;
            vec3 srgbCol = clamp(vColor.rgb * (0.48 + 0.52 * dKey + 0.18 * dFill) + vec3(glassSpec), 0.0, 1.0);
            if (cadEdgesMode) {
                float rimInk = 1.0 - smoothstep(0.08, 0.22, ndotv);
                vec3 inkCol = isDark ? vec3(0.06, 0.08, 0.11) : vec3(0.05, 0.07, 0.10);
                srgbCol = mix(srgbCol, inkCol, rimInk * 0.72);
            }
            if (vRim.a > 0.001) {
                srgbCol = applySelectionRim(srgbCol, N, ndotv, vRim, 1.0);
            }
            float outAlpha = clamp(vColor.a + pow(max(0.0, 1.0 - ndotv), 3.0) * 0.24, 0.34, 0.72);
            outColor = vec4(clamp(srgbCol, 0.0, 1.0), outAlpha);
            return;
        }

        vec3 baseSrgb = vColor.rgb;
        if (vMat.x >= 0.0 && vMat.w > 0.5) {
            // Subtle shade distinction for hinged control surfaces.
            baseSrgb *= 0.92;
        }
        float specCad = pow(ndothCad, 28.0) * 0.22;
        if (isInteriorWall) {
            // Smooth Half-Lambert cavity lighting eliminates diagonal terminator
            // seams across concave inner nose domes and hollow tubes.
            float iKey  = 0.5 + 0.5 * dot(N, lKey);
            float iFill = 0.5 + 0.5 * dot(N, lFill);
            shade   = (0.30 + 0.08 * hemi + 0.26 * dHead + 0.24 * iKey + 0.12 * iFill) * 0.92;
            specCad *= 0.18;
        }
        vec3 srgbCol = clamp(baseSrgb * shade + vec3(specCad), 0.0, 1.0);

        if (cadEdgesMode && vColor.a > 0.95) {
            srgbCol = applyCADSilhouetteContour(srgbCol, Ngeom, ndotv, isDark);
        }
        if (vRim.a > 0.001) {
            srgbCol = applySelectionRim(srgbCol, N, ndotv, vRim, 1.0);
        }
        outColor = vec4(clamp(srgbCol, 0.0, 1.0), vColor.a);
        return;
    }

    // Case 2: Physically-Based Aerospace Livery & Class-A CAD Surface (metallic >= 0.0)
    if (vMat.x >= 0.0) {
        float metallic  = clamp(vMat.x, 0.0, 1.0);
        float roughness = clamp(vMat.y, 0.08, 0.96);

        // Separate matte/satin dielectrics (metallic < 0.25) from bare metals (metallic > 0.55)
        float metalFactor = smoothstep(0.22, 0.68, metallic);
        float ramFactor   = (1.0 - smoothstep(0.15, 0.32, metallic)) * smoothstep(0.45, 0.65, roughness);

        // Pure, smooth, untextured Class-A CAD / aerospace skin (zero procedural blotches, grain, or speckle noise).
        vec3 Ns = N;
        float ndotvS = clamp(dot(Ns, V), 0.0, 1.0);
        float hemiS  = 0.5 + 0.5 * Ns.z;

        vec3 baseLinear = srgbToLinear(vColor.rgb);

        // Apply GPU-textured planar decals (512x512 native sharpness) over PBR skin before lighting
        if (uDecals.header.x > 0) {
            int roleClass = int(floor(vMat.z + 0.5));
            applyGPUDecals(vWorldPos, Ngeom, roleClass, baseLinear, metallic, roughness);
            metalFactor = smoothstep(0.22, 0.68, metallic);
            ramFactor   = (1.0 - smoothstep(0.15, 0.32, metallic)) * smoothstep(0.45, 0.65, roughness);
        }

        // Subtle material contrast on movable control-surface assemblies (flaps, ailerons, ruddervators).
        // Physical 3D recessed hinge coves in scene.go supply real beveled specular rims & cavity shadows.
        if (vMat.w > 0.5) {
            baseLinear *= 0.94;
            roughness   = clamp(roughness + 0.045, 0.08, 0.96);
        }
        if (isInteriorWall) {
            roughness = max(roughness, 0.72);
        }

        float smooth1 = 1.0 - roughness;

        // Schlick Fresnel: low dielectric F0 (0.04 for primer/paint/RAM), tinted alloy F0 for bare metal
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
        // Soften direct specular on matte/satin non-metals (CAD primer, matte RAM)
        directSpec *= mix(1.0, 0.34, ramFactor);

        // Analytical Aerospace Studio HDRI IBL reflection along reflected vector R
        vec3 R = reflect(-V, Ns);
        vec3 envRefl = sampleEnvLinear(R, roughness, isDark);
        vec3 blurredEnv = mix(envRefl, ambCol * 1.12, clamp(roughness * roughness * 0.72, 0.0, 0.85));
        float nonMetalEnv = 0.24 * smooth1 * smooth1 * mix(1.0, 0.42, ramFactor);
        float envWeight = mix(nonMetalEnv, 0.82 + 0.22 * smooth1, metalFactor);
        vec3 iblSpec = blurredEnv * F_ibl * envWeight * (0.68 + 0.32 * contactAO);

        // Clean grazing Fresnel highlight along metallic contours (zero on non-metals)
        float metalSheen = metalFactor * smooth1 * pow(1.0 - ndotvS, 3.0) * 0.16;
        if (isInteriorWall) {
            // Concave interior walls of hollow tubes/ducts: readable wrap diffuse + hemisphere fill, matte cavity.
            diffuse = baseLinear * max(kd, 0.36) * (ambCol * 1.15 + keyCol * diff0W * 0.48 + fillCol * diff1W * 0.34 + rimLCol * diff2W * 0.24);
            directSpec *= 0.14;
            iblSpec *= 0.14;
            metalSheen *= 0.10;
        }
        vec3 linearCol = (diffuse + directSpec + iblSpec) * cavityAO + baseLinear * metalSheen;

        // Calibrated exposure + ACES filmic tone map + sRGB encode
        float exposure = isDark ? 1.22 : 1.08;
        vec3 srgbCol = linearToSrgb(acesToneMap(linearCol * exposure));

        // SolidWorks / CATIA dark grazing silhouette contour in EDGES mode (opaque skin only)
        if (cadEdgesMode && vColor.a > 0.95) {
            srgbCol = applyCADSilhouetteContour(srgbCol, Ngeom, ndotv, isDark);
        }

        // Non-selection custom rim (failing crimson / sub-surface highlight); zero amber washout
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
        if (vRim.a > 0.90 && vRim.r > 0.85 && vRim.b < 0.20) {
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
    float hwRough = clamp(mix(0.48, 0.30, hwMetal), 0.22, 0.90);
    if (isInteriorWall) {
        hwRough = max(hwRough, 0.72);
    }
    float hwSmooth = 1.0 - hwRough;

    vec3 F0_hw = mix(vec3(0.045), max(baseLin, vec3(0.32)), hwMetal);
    vec3 F_hw  = F0_hw + (max(vec3(hwSmooth), F0_hw) - F0_hw) * pow(1.0 - ndotv, 5.0);

    vec3 R = reflect(-V, N);
    vec3 envRefl = sampleEnvLinear(R, hwRough, isDark);

    vec3 keyCol  = isDark ? vec3(1.20, 1.16, 1.10) : vec3(1.24, 1.19, 1.11);
    vec3 fillCol = isDark ? vec3(0.32, 0.37, 0.46) : vec3(0.36, 0.44, 0.56);
    vec3 rimLCol = isDark ? vec3(0.36, 0.44, 0.58) : vec3(0.26, 0.34, 0.44);
    vec3 ambCol  = isDark ? mix(vec3(0.11, 0.125, 0.15), vec3(0.19, 0.22, 0.27), hemi)
                          : mix(vec3(0.15, 0.16, 0.18), vec3(0.25, 0.31, 0.40), hemi);

    vec3 hwDiff = baseLin * (1.0 - 0.80 * hwMetal) * (ambCol + groundBounce + keyCol * diff0 * 0.84 + fillCol * diff1 * 0.36 + rimLCol * diff2 * 0.28);
    vec3 hwSpec = evalGGXDirect(N, V, L0, ndotv, hwRough, F0_hw) * keyCol * 0.86
                + evalGGXDirect(N, V, L2, ndotv, hwRough, F0_hw) * rimLCol * 0.54;
    vec3 hwIBL  = mix(envRefl, ambCol * 1.22, hwRough * hwRough * 0.50) * F_hw * mix(0.34, 0.94, hwMetal);
    if (isInteriorWall) {
        const float iWrap = 0.35;
        float iDiff0 = max(0.0, (dot(N, L0) + iWrap) / (1.0 + iWrap));
        float iDiff1 = max(0.0, (dot(N, L1) + iWrap) / (1.0 + iWrap));
        float iDiff2 = max(0.0, (dot(N, L2) + iWrap) / (1.0 + iWrap));
        hwDiff = baseLin * max(1.0 - 0.80 * hwMetal, 0.36) * (ambCol * 1.15 + keyCol * iDiff0 * 0.48 + fillCol * iDiff1 * 0.32 + rimLCol * iDiff2 * 0.22);
        hwSpec *= 0.14;
        hwIBL  *= 0.14;
    }
    vec3 hwLin  = (hwDiff + hwSpec + hwIBL) * cavityAO;

    // X-Ray ghost shell / non-selection subtle rim
    bool isSelAccent = (vRim.a > 0.90 && vRim.r > 0.85 && vRim.b < 0.20);
    if (!isSelAccent && vRim.a > 0.001) {
        hwLin += srgbToLinear(vRim.rgb) * vRim.a * pow(1.0 - ndotv, 2.8) * 0.65;
    }

    float hwExposure = isDark ? 1.20 : 1.08;
    vec3 srgbCol = linearToSrgb(acesToneMap(hwLin * hwExposure));
    if (cadEdgesMode && vColor.a > 0.95) {
        srgbCol = applyCADSilhouetteContour(srgbCol, Ngeom, ndotv, isDark);
    }
    if (isSelAccent) {
        srgbCol = applySelectionRim(srgbCol, N, ndotv, vRim, 1.0);
    }

    // For translucent X-Ray ghost skin, boost alpha along silhouette edges for studio cutaway clarity
    float outAlpha = vColor.a;
    if (outAlpha < 0.35 && vRim.a > 0.5) {
        outAlpha = clamp(outAlpha + pow(1.0 - ndotv, 2.6) * 0.46, 0.0, 0.85);
    }
    outColor = vec4(clamp(srgbCol, 0.0, 1.0), outAlpha);
}
