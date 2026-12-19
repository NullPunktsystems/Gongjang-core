#version 450

layout(push_constant) uniform BgPC {
    vec4 topColor; // rgb = top backdrop color (linear), a = horizonY
    vec4 midColor; // rgb = mid backdrop color (linear), a = isDark (1.0 dark, 0.0 light)
    vec4 botColor; // rgb = bottom backdrop color (linear), a = aspect (w/h)
} pc;

layout(location = 0) in vec2 vUV;
layout(location = 0) out vec4 outColor;

float ign(vec2 p) {
    return fract(52.9829189 * fract(dot(p, vec2(0.06711056, 0.00583715))));
}

void main() {
    vec3 top = clamp(pc.topColor.rgb, 0.0, 1.0);
    vec3 bot = clamp(pc.botColor.rgb, 0.0, 1.0);
    vec3 col = bot;
    if (pc.midColor.a > 0.5) {
        float t = smoothstep(0.0, 1.0, clamp(vUV.y, 0.0, 1.0));
        col = mix(top, bot, t);
        float n1 = ign(gl_FragCoord.xy);
        float n2 = ign(gl_FragCoord.xy + vec2(17.0, 31.0));
        float dither = (n1 - n2) * (0.5 / 255.0);
        col = clamp(col + vec3(dither), 0.0, 1.0);
    }
    outColor = vec4(col, 1.0);
}
