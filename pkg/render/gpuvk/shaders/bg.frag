#version 450

layout(push_constant) uniform BgPC {
    vec4 topColor; // rgb = radial center lift color (dark: #07070A, light: #E8E6DF), a = unused
    vec4 midColor; // rgb = unused, a = isDark (1.0 dark, 0.0 light)
    vec4 botColor; // rgb = outer backdrop color (dark: #000000, light: #E8E6DF), a = aspect (w/h)
} pc;

layout(location = 0) in vec2 vUV;
layout(location = 0) out vec4 outColor;

void main() {
    vec3 outer = clamp(pc.botColor.rgb, 0.0, 1.0);
    if (pc.midColor.a > 0.5) {
        vec3 center = clamp(pc.topColor.rgb, 0.0, 1.0);
        vec2 d = (vUV - vec2(0.5)) * 2.0;
        float r = clamp(length(d), 0.0, 1.0);
        float lift = 1.0 - smoothstep(0.0, 1.0, r);
        outColor = vec4(mix(outer, center, lift * lift), 1.0);
        return;
    }
    outColor = vec4(outer, 1.0);
}
