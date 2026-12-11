#version 450

layout(push_constant) uniform BgPC {
    vec4 topColor; // rgb = zenith/upper, a = horizonY (0..1)
    vec4 midColor; // rgb = horizon glow/haze, a = isDark (1.0 dark, 0.0 light)
    vec4 botColor; // rgb = nadir/tarmac, a = aspect (w/h)
} pc;

layout(location = 0) in vec2 vUV;
layout(location = 0) out vec4 outColor;

void main() {
    vec2 uv = clamp(vUV, 0.0, 1.0);
    float horizonY = clamp(pc.topColor.a, 0.12, 0.88);
    float isDark   = pc.midColor.a;
    float aspect   = max(pc.botColor.a, 0.5);

    vec3 col;
    if (isDark > 0.5) {
        // Rich deep charcoal studio backdrop with subtle atmospheric horizon glow
        float above = clamp((horizonY - uv.y) / max(horizonY, 0.01), 0.0, 1.0);
        float below = clamp((uv.y - horizonY) / max(1.0 - horizonY, 0.01), 0.0, 1.0);

        vec3 upper = mix(pc.midColor.rgb, pc.topColor.rgb, pow(above, 0.72));
        vec3 lower = mix(pc.midColor.rgb * 0.84, pc.botColor.rgb, pow(below, 0.65));
        float split = smoothstep(horizonY - 0.035, horizonY + 0.035, uv.y);
        col = mix(upper, lower, split);

        // Soft studio horizon glow + gentle centered radial key vignette
        float hBand = exp(-pow((uv.y - horizonY) / 0.14, 2.0));
        col += vec3(0.035, 0.044, 0.058) * hBand;

        vec2 centered = vec2((uv.x - 0.5) * aspect, uv.y - 0.5);
        float rad = length(centered);
        float spot = exp(-rad * rad * 1.45);
        col += vec3(0.028, 0.034, 0.044) * spot;
        col *= 1.0 - 0.14 * smoothstep(0.65, 1.45, rad);
    } else {
        // Daylight atmospheric sky above horizon + neutral airfield tarmac below
        float above = clamp((horizonY - uv.y) / max(horizonY, 0.01), 0.0, 1.0);
        float below = clamp((uv.y - horizonY) / max(1.0 - horizonY, 0.01), 0.0, 1.0);

        // Rayleigh-inspired blue zenith -> mid-sky -> pale atmospheric horizon haze
        vec3 midSky = mix(pc.midColor.rgb, pc.topColor.rgb, 0.48);
        vec3 sky = mix(pc.midColor.rgb, midSky, smoothstep(0.0, 0.42, above));
        sky = mix(sky, pc.topColor.rgb, smoothstep(0.32, 1.0, above));

        // Subtle atmospheric horizon Mie glow
        float mie = exp(-pow((uv.y - horizonY) / 0.09, 2.0));
        sky += vec3(0.075, 0.078, 0.072) * mie;

        // Neutral airfield studio tarmac receding into horizon haze
        vec3 tarmacHorizon = mix(pc.midColor.rgb, pc.botColor.rgb, 0.32);
        vec3 ground = mix(tarmacHorizon, pc.botColor.rgb, pow(below, 0.55));
        ground = mix(ground, pc.botColor.rgb * 0.86, smoothstep(0.45, 1.0, below));

        // Soft atmospheric horizon blend (crisp yet natural, no harsh 1px stairstep)
        float groundMask = smoothstep(horizonY - 0.010, horizonY + 0.014, uv.y);
        col = mix(sky, ground, groundMask);
    }

    // Subtle dither to eliminate 8-bit gradient banding
    float n = fract(sin(dot(gl_FragCoord.xy, vec2(12.9898, 78.233))) * 43758.5453);
    col += (n - 0.5) / 255.0;
    outColor = vec4(clamp(col, 0.0, 1.0), 1.0);
}
