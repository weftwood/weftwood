import{a,b as s,c as m,d as f,e as u,f as w}from"/assets/chunks/chunk-ZZK3DOCC.js";import{a as _,b as o,e as c}from"/assets/chunks/chunk-6HKBLX6O.js";c("weftRouteed57407ef0415afb_RingsShader",(r,i)=>{let t=o(a(i.Warm)),l=o(s(i.Rings)),v=r,d=_,p=()=>{t.update(n=>!n),l.update(n=>n===4?7:4)},e=m(r);f(e.element(2),"aria-pressed",()=>a(t()),"attribute"),u(e.element(2),"click",p),w(e.element(1),`		uniform bool warm;
		uniform float rings;

		void main() {
			vec2 uv = gl_FragCoord.xy / u_resolution;
			float scale = min(u_resolution.x, u_resolution.y);
			vec2 p = (gl_FragCoord.xy - 0.5 * u_resolution) / scale;
			vec2 ptr = (u_pointer - 0.5) * (u_resolution / scale);

			float d1 = length(p - vec2(-0.22, 0.10));
			float d2 = length(p - vec2(0.24, -0.14));
			float dp = length(p - ptr);

			float w1 = 0.5 + 0.5 * sin(d1 * rings * 6.2831 - u_time * 1.6);
			float w2 = 0.5 + 0.5 * cos(d2 * rings * 4.5 + u_time * 1.2);
			float ripple = exp(-dp * 4.0) * (0.25 + 0.75 * u_motion) * (0.5 + 0.5 * sin(dp * 26.0 - u_time * 3.5));
			float band = clamp(0.55 * w1 + 0.45 * w2 + ripple * 0.35, 0.0, 1.0);

			vec3 coolA = vec3(0.06, 0.22, 0.56);
			vec3 coolB = vec3(0.14, 0.74, 0.90);
			vec3 warmA = vec3(0.58, 0.12, 0.14);
			vec3 warmB = vec3(0.98, 0.68, 0.20);

			vec3 base = warm ? mix(warmA, warmB, band) : mix(coolA, coolB, band);
			vec3 accent = warm ? vec3(0.95, 0.42, 0.22) : vec3(0.22, 0.86, 0.78);
			vec3 rgb = mix(base, accent, uv.x * 0.25 + uv.y * 0.20);
			color = vec4(rgb, 1.0);
		}
	`,[["warm",1,()=>t()],["rings",0,()=>l()]],"page.weft",31)});
