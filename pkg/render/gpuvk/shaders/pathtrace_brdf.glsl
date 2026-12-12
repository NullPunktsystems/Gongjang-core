// Studio gradient dome + optional sharp reflection cards (enabled ONLY for
// glossy specular / glass rays so diffuse cosine bounces never suffer 300:1
// NEE-duplicated pinhole variance blotches).
vec3 evalStudioDome(vec3 rd, bool isPrimary, bool allowSharpCards) {
    float up = clamp(rd.z, -1.0, 1.0);
    if (u.darkTheme != 0) {
        vec3 nadir   = vec3(0.010, 0.012, 0.017);
        vec3 horizon = vec3(0.036, 0.044, 0.058);
        vec3 zenith  = vec3(0.022, 0.028, 0.040);
        vec3 col = (up >= 0.0) ? mix(horizon, zenith, pow(up, 0.55))
                               : mix(horizon * 0.72, nadir, pow(-up, 0.50));
        if (!isPrimary) {
            // Smooth broad studio horizon cyclorama bounce (low-variance for all rays)
            float horizBand = exp(-abs(up) * 6.5);
            col += vec3(0.16, 0.20, 0.27) * horizBand;
            // Gentle overhead soft fill dome (no sharp spike for diffuse rays)
            col += vec3(0.09, 0.10, 0.12) * smoothstep(0.15, 0.85, up);

            if (allowSharpCards) {
                // Crisp automotive/aerospace studio reflection strips for glossy metal & glass
                float stripZ = smoothstep(0.76, 0.92, rd.z);
                float stripY = smoothstep(0.18, 0.01, abs(rd.y));
                col += vec3(3.6, 3.8, 4.1) * stripZ * stripY;

                const vec3 warmDir = normalize(vec3(-0.55, -0.58, 0.60));
                col += vec3(2.4, 2.2, 1.85) * pow(max(0.0, dot(rd, warmDir)), 24.0);

                const vec3 coolDir = normalize(vec3(0.62, 0.54, 0.56));
                col += vec3(1.5, 2.0, 2.9) * pow(max(0.0, dot(rd, coolDir)), 20.0);
            }
        }
        return col;
    }

    vec3 tarmac  = vec3(0.22, 0.24, 0.27);
    vec3 horizon = vec3(0.70, 0.78, 0.88);
    vec3 zenith  = vec3(0.16, 0.36, 0.70);
    vec3 col = (up >= 0.0) ? mix(horizon, zenith, pow(up, 0.55))
                           : mix(horizon * 0.6, tarmac, pow(-up, 0.50));
    if (!isPrimary && allowSharpCards) {
        const vec3 sunDir = normalize(vec3(-0.45, -0.45, 0.77));
        col += vec3(3.6, 3.3, 2.8) * pow(max(0.0, dot(rd, sunDir)), 28.0);
    }
    return col;
}

// Hue-preserving luminance clamp for indirect/glossy firefly suppression
vec3 clampLuminance(vec3 c, float maxLum) {
    float lum = dot(c, vec3(0.2126, 0.7152, 0.0722));
    if (lum > maxLum && lum > 1e-6) {
        c *= (maxLum / lum);
    }
    return c;
}

// Cook-Torrance GGX BSDF evaluation split into diffuse & representative-point specular
vec3 evalBRDFDiffuse(HitInfo h, vec3 V, vec3 L) {
    float ndotl = max(0.0, dot(h.normal, L));
    if (ndotl <= 1e-4) {
        return vec3(0.0);
    }
    vec3 H = normalize(V + L);
    float vdoth = max(0.0, dot(V, H));
    float dielecF0 = pow((1.0 - h.ior) / (1.0 + h.ior), 2.0);
    vec3 F0 = mix(vec3(dielecF0), h.albedo, h.metallic);
    vec3 F  = F0 + (vec3(1.0) - F0) * pow(1.0 - vdoth, 5.0);
    vec3 kd = (vec3(1.0) - F) * (1.0 - h.metallic) * (1.0 - h.transmission);
    return kd * h.albedo * INV_PI * ndotl;
}

vec3 evalBRDFSpecularArea(HitInfo h, vec3 V, vec3 L, float lightRadius, float lightDist) {
    float ndotl = max(0.0, dot(h.normal, L));
    float ndotv = max(1e-4, dot(h.normal, V));
    if (ndotl <= 1e-4) {
        return vec3(0.0);
    }
    vec3 H = normalize(V + L);
    float ndoth = max(0.0, dot(h.normal, H));
    float vdoth = max(0.0, dot(V, H));

    float a = max(h.roughness * h.roughness, 0.002);
    // Karis representative-point area-light roughness broadening & energy normalization
    float aPrime = clamp(a + 0.5 * lightRadius / max(lightDist, 0.25), a, 1.0);
    float normFactor = (a / aPrime) * (a / aPrime);
    float a2 = aPrime * aPrime;
    float dDenom = ndoth * ndoth * (a2 - 1.0) + 1.0;
    float D = (a2 / (PI * dDenom * dDenom)) * normFactor;

    float k = (h.roughness + 1.0);
    k = (k * k) * 0.125;
    float G = (ndotv / (ndotv * (1.0 - k) + k)) * (ndotl / (ndotl * (1.0 - k) + k));

    float dielecF0 = pow((1.0 - h.ior) / (1.0 + h.ior), 2.0);
    vec3 F0 = mix(vec3(dielecF0), h.albedo, h.metallic);
    vec3 F  = F0 + (vec3(1.0) - F0) * pow(1.0 - vdoth, 5.0);

    vec3 spec = (D * G * F) / max(4.0 * ndotv * ndotl, 0.002);

    // Optional aerospace clearcoat lobe
    if (h.coatWeight > 0.01) {
        float ca = 0.06;
        float caPrime = clamp(ca + 0.35 * lightRadius / max(lightDist, 0.25), ca, 1.0);
        float cNorm = (ca / caPrime) * (ca / caPrime);
        float ca2 = caPrime * caPrime;
        float cd = ndoth * ndoth * (ca2 - 1.0) + 1.0;
        float cD = (ca2 / (PI * cd * cd)) * cNorm;
        float cF = 0.04 + 0.96 * pow(1.0 - vdoth, 5.0);
        spec += vec3(cD * cF * h.coatWeight * 0.38);
    }

    return spec * ndotl;
}

// Evaluate direct lighting from a rectangular studio softbox area light (analytical specular + soft shadow NEE)
vec3 evalAreaLight(
    HitInfo h,
    vec3 V,
    vec3 lightPos,
    vec3 lightTarget,
    float sizeX,
    float sizeY,
    vec3 radiance,
    inout uint rng
) {
    vec3 lFwd = normalize(lightTarget - lightPos);
    vec3 lRight, lUp;
    buildONB(lFwd, lRight, lUp);

    float rx = rand01(rng) - 0.5;
    float ry = rand01(rng) - 0.5;
    vec3 samplePos = lightPos + lRight * (rx * sizeX) + lUp * (ry * sizeY);

    vec3 toLight = samplePos - h.pos;
    float dist2 = dot(toLight, toLight);
    float dist = sqrt(dist2);
    vec3 L = toLight / max(dist, 1e-4);

    float ndotl = dot(h.normal, L);
    float lightCos = max(0.0, dot(lFwd, -L));

    // Representative point on rectangular softbox closest to reflection ray R for silky zero-noise metal specular
    vec3 R = reflect(-V, h.normal);
    float rDotF = dot(R, lFwd);
    vec3 specPos = lightPos;
    if (rDotF < -1e-4) {
        float tPlane = dot(lightPos - h.pos, lFwd) / rDotF;
        if (tPlane > 0.0) {
            vec3 dPlane = (h.pos + R * tPlane) - lightPos;
            float px = clamp(dot(dPlane, lRight), -0.5 * sizeX, 0.5 * sizeX);
            float py = clamp(dot(dPlane, lUp),    -0.5 * sizeY, 0.5 * sizeY);
            specPos = lightPos + lRight * px + lUp * py;
        }
    }
    vec3 toSpec = specPos - h.pos;
    float specDist2 = dot(toSpec, toSpec);
    float specDist = sqrt(specDist2);
    vec3 Lspec = toSpec / max(specDist, 1e-4);
    float ndotLspec = dot(h.normal, Lspec);
    float specLightCos = max(0.0, dot(lFwd, -Lspec));

    if (ndotl <= 1e-4 && ndotLspec <= 1e-4) {
        return vec3(0.0);
    }
    if (lightCos <= 1e-4 && specLightCos <= 1e-4) {
        return vec3(0.0);
    }

    vec3 shadowOrig = h.pos + h.geoNormal * (EPS * 2.5);
    vec3 shadowDir = (ndotl > 1e-4) ? L : Lspec;
    float shadowDist = (ndotl > 1e-4) ? dist : specDist;
    float vis = traceShadow(shadowOrig, shadowDir, shadowDist - EPS * 4.0);
    if (vis <= 0.0) {
        return vec3(0.0);
    }

    float area = sizeX * sizeY;
    float lightRadius = 0.5 * sqrt(sizeX * sizeY);
    vec3 diffContrib = vec3(0.0);
    if (ndotl > 1e-4 && lightCos > 1e-4) {
        float solidAngle = (area * lightCos) / max(dist2, 0.25);
        diffContrib = evalBRDFDiffuse(h, V, L) * solidAngle;
    }
    vec3 specContrib = vec3(0.0);
    if (ndotLspec > 1e-4 && specLightCos > 1e-4) {
        float specSolidAngle = (area * specLightCos) / max(specDist2, 0.25);
        specContrib = evalBRDFSpecularArea(h, V, Lspec, lightRadius, specDist) * specSolidAngle;
    }
    return (diffContrib + specContrib) * radiance * vis;
}

// Crisp analytical studio softbox specular reflection for thin-walled glossy fighter canopy glass
vec3 evalGlassSoftboxSpecular(vec3 pos, vec3 N, vec3 V, float rough) {
    vec3 c = u.sceneCenter.xyz;
    float s = max(u.sceneCenter.w, 4.0);
    vec3 R = reflect(-V, N);
    float a = max(rough * rough, 0.0004);
    vec3 sum = vec3(0.0);

    vec3 lPos[3];
    vec2 lSize[3];
    vec3 lRad[3];
    lPos[0] = c + vec3(0.0, 0.0, 1.15 * s);
    lSize[0] = vec2(1.20 * s, 0.26 * s);
    lRad[0] = (u.darkTheme != 0) ? vec3(5.0, 5.2, 5.6) : vec3(6.8, 7.0, 7.2);

    lPos[1] = c + vec3(-0.78 * s, -0.85 * s, 0.85 * s);
    lSize[1] = vec2(0.80 * s, 0.50 * s);
    lRad[1] = (u.darkTheme != 0) ? vec3(6.0, 5.5, 4.7) : vec3(7.2, 6.6, 5.8);

    lPos[2] = c + vec3(0.85 * s, 0.78 * s, 0.60 * s);
    lSize[2] = vec2(0.90 * s, 0.35 * s);
    lRad[2] = (u.darkTheme != 0) ? vec3(3.4, 4.5, 6.0) : vec3(3.0, 4.2, 5.8);

    for (int i = 0; i < 3; i++) {
        vec3 lFwd = normalize(c - lPos[i]);
        float rDotF = dot(R, lFwd);
        if (rDotF >= -1e-4) {
            continue;
        }
        float tPlane = dot(lPos[i] - pos, lFwd) / rDotF;
        if (tPlane <= 0.0) {
            continue;
        }
        vec3 lRight, lUp;
        buildONB(lFwd, lRight, lUp);
        vec3 dPlane = (pos + R * tPlane) - lPos[i];
        float hx = 0.5 * lSize[i].x;
        float hy = 0.5 * lSize[i].y;
        float px = clamp(dot(dPlane, lRight), -hx, hx);
        float py = clamp(dot(dPlane, lUp),    -hy, hy);
        vec3 closest = lPos[i] + lRight * px + lUp * py;
        vec3 L = normalize(closest - pos);
        float cosAng = max(0.0, dot(R, L));
        // Razor-sharp optical canopy glass specular ribbon (no foggy blur)
        float lobe = pow(cosAng, max(120.0, 4.5 / max(a, 0.001)));
        sum += lRad[i] * lobe;
    }
    return sum;
}

// 3-Point Aerospace Studio Softbox Lighting Rig
vec3 sampleStudioLights(HitInfo h, vec3 V, int bounce, inout uint rng) {
    vec3 c = u.sceneCenter.xyz;
    float s = max(u.sceneCenter.w, 4.0);

    // 1. Overhead Main Softbox Strip
    vec3 p0 = c + vec3(0.0, 0.0, 1.15 * s);
    vec3 r0 = (u.darkTheme != 0) ? vec3(4.6, 4.8, 5.2) : vec3(6.8, 7.0, 7.2);
    // 2. Warm Front-3/4 Key Softbox
    vec3 p1 = c + vec3(-0.78 * s, -0.85 * s, 0.85 * s);
    vec3 r1 = (u.darkTheme != 0) ? vec3(6.2, 5.6, 4.8) : vec3(7.4, 6.8, 6.0);
    // 3. Cool Aft-3/4 Rim Softbox
    vec3 p2 = c + vec3(0.85 * s, 0.78 * s, 0.60 * s);
    vec3 r2 = (u.darkTheme != 0) ? vec3(3.4, 4.6, 6.4) : vec3(3.0, 4.2, 6.0);

    if (bounce == 0) {
        // Sample all 3 studio softboxes on primary hit for ultra-clean shadows even at 4-8 spp
        vec3 sum = evalAreaLight(h, V, p0, c, 1.20 * s, 0.26 * s, r0, rng);
        sum += evalAreaLight(h, V, p1, c, 0.80 * s, 0.50 * s, r1, rng);
        sum += evalAreaLight(h, V, p2, c, 0.90 * s, 0.35 * s, r2, rng);
        return sum;
    }

    // On secondary bounces, pick 1 random softbox (3x weight)
    float uPick = rand01(rng);
    if (uPick < 0.3333333) {
        return 3.0 * evalAreaLight(h, V, p0, c, 1.20 * s, 0.26 * s, r0, rng);
    } else if (uPick < 0.6666667) {
        return 3.0 * evalAreaLight(h, V, p1, c, 0.80 * s, 0.50 * s, r1, rng);
    }
    return 3.0 * evalAreaLight(h, V, p2, c, 0.90 * s, 0.35 * s, r2, rng);
}

// GGX importance-sampled microfacet half-vector
vec3 sampleGGX(vec3 N, float roughness, inout uint rng) {
    float r1 = rand01(rng);
    float r2 = rand01(rng);
    float a = max(roughness * roughness, 0.002);
    float phi = 2.0 * PI * r1;
    float cosTheta = sqrt((1.0 - r2) / (1.0 + (a * a - 1.0) * r2));
    float sinTheta = sqrt(max(0.0, 1.0 - cosTheta * cosTheta));

    vec3 T, B;
    buildONB(N, T, B);
    return normalize(T * (cos(phi) * sinTheta) + B * (sin(phi) * sinTheta) + N * cosTheta);
}

// Cosine-weighted hemisphere sampling
vec3 sampleCosineHemi(vec3 N, inout uint rng) {
    float r1 = rand01(rng);
    float r2 = rand01(rng);
    float phi = 2.0 * PI * r1;
    float r = sqrt(r2);
    float z = sqrt(max(0.0, 1.0 - r2));
    vec3 T, B;
    buildONB(N, T, B);
    return normalize(T * (cos(phi) * r) + B * (sin(phi) * r) + N * z);
}

// Blender 4.0+ / Troy Sobotka AgX Filmic Tone Mapping
vec3 agxDefaultContrastApprox(vec3 x) {
    vec3 x2 = x * x;
    vec3 x4 = x2 * x2;
    return + 15.5     * x4 * x2
           - 40.14    * x4 * x
           + 31.96    * x4
           - 6.868    * x2 * x
           + 0.4298   * x2
           + 0.1191   * x
           - 0.00232;
}

vec3 agxToneMap(vec3 val) {
    const mat3 agxMat = mat3(
        0.842479062253094, 0.0423282422610123, 0.0423756549057051,
        0.0784335999999992, 0.878468636469772, 0.0784336,
        0.0792237451477643, 0.0791661274605434, 0.879142973793104
    );
    const mat3 agxInvMat = mat3(
        1.19687900512017, -0.0528968517574562, -0.0529716355144438,
        -0.0980208811401368, 1.15190312990417, -0.0980434501171241,
        -0.0990297440797205, -0.0989611768448433, 1.15107367264116
    );
    const float minEv = -12.47393;
    const float maxEv = 4.026069;

    val = max(val, vec3(1e-6));
    val = agxMat * val;
    val = clamp(log2(val), minEv, maxEv);
    val = (val - minEv) / (maxEv - minEv);
    val = agxDefaultContrastApprox(val);
    val = agxInvMat * val;
    return clamp(val, 0.0, 1.0);
}

uint packRGBA8(vec3 srgb) {
    uvec3 c = uvec3(clamp(srgb, 0.0, 1.0) * 255.0 + 0.5);
    return (255u << 24u) | (c.b << 16u) | (c.g << 8u) | c.r;
}
