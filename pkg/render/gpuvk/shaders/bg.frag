#version 450

layout(push_constant) uniform BgPC {
    vec4 topColor; // rgb = flat studio backdrop color, a = unused
    vec4 midColor; // rgb = flat studio backdrop color, a = isDark (1.0 dark, 0.0 light)
    vec4 botColor; // rgb = flat studio backdrop color, a = aspect (w/h)
} pc;

layout(location = 0) in vec2 vUV;
layout(location = 0) out vec4 outColor;

void main() {
    // Pure flat matte CAD studio drafting canvas — zero sky gradients, zero horizon glow, zero vignette.
    vec3 col = clamp(pc.botColor.rgb, 0.0, 1.0);
    outColor = vec4(col, 1.0);
}
