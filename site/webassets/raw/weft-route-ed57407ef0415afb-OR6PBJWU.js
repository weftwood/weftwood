import"/assets/chunks/chunk-L4S3A7LL.js";import{a as ct,b as mt,c as g,d as dt,e as P,f as H,g as X,h as Y,i as x,j as ut,k as _t}from"/assets/chunks/chunk-YJWY5S4A.js";import{a as y,b as R,c as lt,d as ft,f as B}from"/assets/chunks/chunk-7AHQY6NR.js";var Dt=P(""),Ot=P("<p>Shipping is free from 10 metres.</p>");B("Fabric",(n,_)=>{let l=R(g(_.Metres)),D=lt(()=>dt("*",g(l()),g(_.Price))),M=n,e=y,f=p=>l.update(s=>Math.max(1,s+p)),c=H(n);x(c.element(1),"click",(()=>f(-1))),X(c.range("t2"),()=>g(l())),x(c.element(3),"click",(()=>f(1))),X(c.range("t4"),()=>g(D())),ut(c.range("b5"),()=>g(l())>=10,[[Dt,p=>{}],[Ot,p=>{}]])});var gt=`#version 300 es
`,yt=gt+"void main(){gl_Position=vec4((gl_VertexID&1)*4-1,(gl_VertexID&2)*2-1,0,1);}",A=["u_resolution","u_pointer","u_ratio","u_time","u_motion"],Mt=`${gt}precision highp float;
uniform vec2 ${A[0]},${A[1]};
uniform float ${A.slice(2)};
out vec4 color;
#line 1
`,{min:J,exp:wt,round:pt}=Math,j=new Set,ht=0;function z(n){for(;j.size>n;){let _;for(let l of j)!l.v&&l.l&&(!_||l.t<_.t)&&(_=l);if(!_)break;_.e()}}function bt(n,_,l=[],D="",M=1){let e,f,c,p,s,k,d=0,r=0,m=0,o=0,b=.5,G=.5,Q=.5,Z=.5,q=0,E=0,S,C,tt,et,F=matchMedia("(prefers-reduced-motion: reduce)"),O=F.matches,w={v:!1,t:0,l:null,e:()=>(o=1,T(1))},W=requestAnimationFrame,N=()=>e.isContextLost(),nt=t=>e.getExtension(t),U=()=>!C&&w.v&&!document.hidden&&n.clientWidth&&n.clientHeight,L=(t,i,a)=>(t.addEventListener(i,a),y(()=>t.removeEventListener(i,a))),$=()=>{d&&cancelAnimationFrame(d),d=r=0},ot=t=>{t!==!!tt&&((tt=t)?addEventListener("pointermove",rt,{passive:!0}):removeEventListener("pointermove",rt))},rt=t=>{if(!w.v||O)return;let i=n.getBoundingClientRect(),a=(t.clientX-i.left)/i.width,v=1-(t.clientY-i.top)/i.height;a>=0&&a<=1&&v>=0&&v<=1&&(Q=a,Z=v,E=J(1,E+.15))},T=t=>{$(),ot(!1),j.delete(w),t&&e&&!N()&&(t>1&&f&&e.deleteProgram(f),w.l?.loseContext()),f=c=s=p=S=null,t>1&&(e=w.l=null)},V=t=>{if(C=1,T(2),n.dataset.shader="failed",t){let i=t.trim(),a=i.replace(/\d+:(\d+):/g,(v,h)=>`${D}:${M+ +h-1}:`);n.dispatchEvent(new CustomEvent("weftwood:island-error",{detail:new Error(a===i?`${D}:${M}: ${i}`:a),bubbles:!0}))}},it=()=>{w.l=nt("WEBGL_lose_context"),j.add(w),p=nt("KHR_parallel_shader_compile"),f=e.createProgram();for(let[t,i]of[[35632,Mt+_],[35633,yt]]){let a=e.createShader(t);if(!f||!a)return N()||V();c||(c=a),e.shaderSource(a,i),e.compileShader(a),e.attachShader(f,a),e.deleteShader(a)}e.linkProgram(f),S=1},K=t=>{if(d=0,!U()||o||!e)return;if(S){let h=u=>e.getProgramParameter(f,u);if(p&&!h(37297))return d=W(K);if(S=0,!h(35714)){N()||V(e.getShaderInfoLog(c)||e.getProgramInfoLog(f)||"error");return}c=null,e.useProgram(f),s=[...A,...l.map(u=>u[0])].map(u=>e.getUniformLocation(f,u)),ot(!!(s[1]||s[4]))}let i=J(devicePixelRatio||1,1.5),a=pt(n.clientWidth*i)||1,v=pt(n.clientHeight*i)||1;if((n.width!==a||n.height!==v)&&(n.width=a,n.height=v),e.viewport(0,0,a,v),!O){let h=r&&t>r?J(.05,(t-r)/1e3):0;r=t,m+=h;let u=1-wt(-h*6);b+=(Q-b)*u,G+=(Z-G)*u,q+=(E-q)*u,E*=wt(-h*1.5)}e.uniform2f(s[0],a,v),e.uniform2f(s[1],b,G),e.uniform1f(s[2],i),e.uniform1f(s[3],O?10:m),e.uniform1f(s[4],O?0:q),l.forEach((h,u)=>h[1]?e.uniform1i(s[5+u],k[u]):e.uniform1f(s[5+u],k[u])),e.drawArrays(4,0,3),et||(et=n.dataset.shader="ready"),O||(d=W(K))},I=()=>{if(U()){if(w.t=++ht,o){o===2&&(z(7),o=3,w.l?.restoreContext());return}if(!e){if(z(7),e=n.getContext("webgl2",{premultipliedAlpha:!0,antialias:!1,powerPreference:"low-power"}),!e)return V();it()}d||(d=W(K))}},at=()=>U()?I():$();L(n,"webglcontextlost",t=>{C||(t.preventDefault(),T(0),o===1?(o=2,w.v&&setTimeout(I)):o=3)}),L(n,"webglcontextrestored",()=>{C||(o=0,it(),z(8),I())}),L(F,"change",()=>(O=F.matches,$(),I())),L(document,"visibilitychange",at);let st=[new IntersectionObserver(t=>{let i=!!t.pop().isIntersecting;i!==w.v&&(w.v=i,i?I():(w.t=++ht,$(),z(8)))}),new ResizeObserver(at)];st.forEach(t=>t.observe(n)),ft(()=>{k=l.map(t=>+t[2]()),O&&I()}),y(()=>{C=1,st.forEach(t=>t.disconnect()),T(2)})}var Rt=P('<button data-w-b="3" class="draft-cell" type="button"></button>');B("Loom",(n,_)=>{let l=R(_.Cells),D=R(g(_.Pattern)),M=R(!1),e=n,f=y,c=matchMedia("(prefers-color-scheme: dark)"),p=()=>M.set(c.matches);p(),c.addEventListener("change",p),f(()=>c.removeEventListener("change",p));let s=r=>{let m=l().map(o=>({...o,Over:r(o.ID%4,o.ID>>2,o.Over)}));l.set(m),D.set(m.reduce((o,b)=>o|(b.Over?1<<b.ID:0),0))},k=r=>s((m,o,b)=>o*4+m===r?!b:b),d=H(n);_t(d.element(4),()=>l(),r=>g(r.ID),Rt,(r,m)=>{let o=()=>m();Y(r.element(3),"aria-pressed",()=>mt(o().Over),"attribute"),Y(r.element(3),"aria-label",()=>ct(o().Name),"attribute"),x(r.element(3),"click",(()=>k(o().ID)))}),x(d.element(5),"click",(()=>s((r,m)=>(r+m)%2===0))),x(d.element(6),"click",(()=>s((r,m)=>(r+m)%4<2))),x(d.element(7),"click",(()=>s((r,m)=>((r>>1)+(m>>1))%2===0))),bt(d.element(1),`		uniform int pattern;
		uniform bool dark;

		const float PITCH = 13.0; // CSS pixels between threads
		const float PASS = 1.9;   // seconds for one row

		float soft; // the width of a device pixel, in threads

		// How much of a thread covers this point, and its round shading.
		vec2 thread(float across, float width) {
			float d = abs(across - 0.5) * 2.0;
			float cover = 1.0 - smoothstep(width - 2.0 * soft, width + 2.0 * soft, d);
			return vec2(cover, sqrt(max(0.0, 1.0 - d * d / (width * width))));
		}

		bool over(float thread, float row) {
			int x = int(mod(thread, 4.0)), y = 3 - int(mod(row, 4.0)); // the first row is at the top
			return ((pattern >> (y * 4 + x)) & 1) == 1;
		}

		vec3 warpColor(float i) {
			float stripe = mod(i, 24.0);
			vec3 c = dark ? vec3(0.82, 0.85, 0.93) : vec3(0.93, 0.94, 0.91);
			if (stripe > 19.0) c = vec3(0.95, 0.74, 0.16);
			return c;
		}

		vec3 weftColor(float j) {
			float stripe = mod(j, 16.0);
			vec3 c = vec3(0.16, 0.22, 0.60);
			if (stripe < 2.0) c = vec3(0.78, 0.26, 0.19);
			return c;
		}

		void main() {
			vec2 size = u_resolution / u_ratio;
			vec2 p = gl_FragCoord.xy / u_ratio;
			soft = 1.0 / (PITCH * u_ratio);

			// The pointer presses the threads apart.
			vec2 away = p - u_pointer * size;
			p -= away * exp(-dot(away, away) / 9000.0) * 0.45 * u_motion;

			float time = u_time / PASS;
			float n = floor(time), k = fract(time);
			float beat = smoothstep(0.0, 0.16, k);
			float sent = smoothstep(0.14, 0.92, k);

			float fell = min(size.y * 0.42, 260.0);
			float x = p.x / PITCH, q = (p.y - fell) / PITCH;
			// Rows are counted from the first one woven. The beater packs the row
			// that was laid last, which moves the cloth down, and the next follows.
			float s = q + beat + n;
			float i = floor(x), j = floor(s);
			bool woven = j <= n;

			vec3 ground = dark ? vec3(0.059, 0.071, 0.125) : vec3(0.953, 0.957, 0.941);
			vec3 rgb = ground;

			// The shuttle crosses from the left, then back from the right.
			float side = mod(n, 2.0) < 0.5 ? 1.0 : -1.0;
			float at = size.x * 0.5 + side * (sent - 0.5) * (size.x + 140.0);
			bool laid = woven || (j == n + 1.0 && (at - p.x) * side > 0.0);

			vec2 warp = thread(fract(x), laid ? 0.88 : 0.16);
			vec2 weft = thread(fract(s), 0.92);
			// A thread is brightest where it lies on top, and dips at the sides.
			float crest = 0.62 + 0.38 * sin(3.14159 * fract(s));
			float ridge = 0.62 + 0.38 * sin(3.14159 * fract(x));
			vec3 warpRGB = warpColor(i) * (0.45 + 0.55 * warp.y) * crest;
			vec3 weftRGB = weftColor(j) * (0.45 + 0.75 * weft.y) * ridge;

			if (laid) {
				rgb = ground * (dark ? 0.35 : 0.30);
				if (over(i, j)) {
					rgb = mix(rgb, weftRGB * 0.55, weft.x);
					rgb = mix(rgb, warpRGB, warp.x);
				} else {
					rgb = mix(rgb, warpRGB * 0.55, warp.x);
					rgb = mix(rgb, weftRGB, weft.x);
				}
			} else {
				// Warp waiting to be woven, fading towards the top.
				float up = clamp((p.y - fell) / (size.y - fell), 0.0, 1.0);
				vec3 line = i - floor(i / 24.0) * 24.0 > 19.0 ? vec3(0.90, 0.68, 0.12) : (dark ? vec3(0.42, 0.47, 0.66) : vec3(0.58, 0.61, 0.68));
				rgb = mix(ground, line, warp.x * mix(0.85, 0.07, smoothstep(0.0, 0.5, up)));
			}
			vec2 shuttle = vec2((p.x - at) / 56.0, (s - n - 1.5) / 0.75);
			float body = 1.0 - smoothstep(0.88, 1.0, dot(shuttle, shuttle));
			rgb = mix(rgb, vec3(0.56, 0.33, 0.18) * (1.2 + 0.35 * shuttle.y), body);
			color = vec4(rgb, 1.0);
		}
	`,[["pattern",1,()=>D()],["dark",1,()=>M()]],"loom.weft",50)});
