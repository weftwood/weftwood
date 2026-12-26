import{b as a,c as o,f as s}from"/assets/chunks/chunk-ZZK3DOCC.js";import{c as e,e as n}from"/assets/chunks/chunk-6HKBLX6O.js";n("weftRoute15fd3b65803d56a8_TileCanvas",(t,f)=>{let i=e(()=>a(f.Seed)),l=o(t);s(t,`		uniform int seed;

		void main() {
			vec2 uv = gl_FragCoord.xy / u_resolution;
			float phase = float(seed) * 0.52;
			float angle = u_time * 0.6 + phase;
			mat2 rot = mat2(cos(angle), -sin(angle), sin(angle), cos(angle));
			vec2 q = rot * (uv - 0.5);
			float cell = 0.5 + 0.5 * sin(q.x * 12.0) * cos(q.y * 12.0);
			vec3 a = vec3(0.15 + 0.05 * mod(float(seed), 5.0), 0.25, 0.55);
			vec3 b = vec3(0.85, 0.45 + 0.04 * mod(float(seed), 6.0), 0.35);
			color = vec4(mix(a, b, cell), 1.0);
		}
	`,[["seed",1,()=>i()]],"grid/page.weft",23)});
