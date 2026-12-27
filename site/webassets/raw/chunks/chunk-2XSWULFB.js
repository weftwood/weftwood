import{a as D,b as $,d as O,e as ft,f as ut}from"/assets/chunks/chunk-XIVPCPHJ.js";function yt(t){if(/[\x00-\x1f\x7f]/.test(t))return"#ZgotmplZ";t=t.replace(/^ +| +$/g,"");let e=t.match(/^([^:/?#]*):/);if(!e)return t;let o=e[1].replace(/\u0130/g,"i").toLowerCase();return["http","https","mailto","tel"].includes(o)?t:"#ZgotmplZ"}function dt(t){if(typeof t!="string"||/[\uD800-\uDFFF]/u.test(t))throw new TypeError("weftwood: expected a Unicode wire string");return t}function pt(t){if(typeof t!="boolean")throw new TypeError("weftwood: expected a wire boolean");return t}function E(t){if(!Number.isSafeInteger(t))throw new RangeError("weftwood: integer exceeds \xB1(2^53-1)");return t}function It(t,e,o){switch(e=BigInt(e),o=BigInt(o),t){case"+":return E(Number(e+o));case"-":return E(Number(e-o));case"*":return E(Number(e*o));case"/":return Number(e/o);case"%":return Number(e%o)}}var Tt=new TextEncoder;var B=t=>String(t).replace(/\0/g,"\uFFFD");function mt(t){let e=new WeakMap;return o=>{let s=e.get(o);return s||(s=o.createElement("template"),s.innerHTML=t,e.set(o,s)),s.content.cloneNode(!0)}}function A(t){throw new Error(`weftwood: compiler marker mismatch (${t})`)}function N(t,e=null){let o=new Map,s=new Map;function d(n,c){for(;n&&n!==c;n=n.nextSibling)if(n.nodeType===1)n.hasAttribute("data-k")||(r(n),d(n.firstChild,null));else if(n.nodeType===8){let a=/^w:([bto]\d+)(?::[01])?$/.exec(n.data);if(!a)continue;let[,u]=a,h=n.nextSibling;for(;h&&h!==c&&!(h.nodeType===8&&h.data==="/w:"+u);)h=h.nextSibling;(!h||h===c||s.has(u))&&A(u),s.set(u,[n,h]),n=h}}function r(n){let c=n.getAttribute("data-w-b");c!==null&&(o.has(c)&&A(c),o.set(c,n))}return e?d(t.nextSibling,e):(t.nodeType===1&&r(t),d(t.firstChild,null)),{element:n=>o.get(String(n))??A(n),range:n=>s.get(n)??A(n)}}function ht(t,e){for(;t.nextSibling!==e;)t.nextSibling.remove()}function Mt([t,e],o){O(()=>{let s=B(o()),d=t.nextSibling;if(s&&d?.nodeType===3&&d.nextSibling===e){d.data!==s&&(d.data=s);return}ht(t,e),s&&e.before(e.ownerDocument.createTextNode(s))})}function X(t,e,o,s){let d,r=!0;O(()=>{let n=o(),c=s==="boolean"||s==="checked",a;c?a=n?"":null:s==="url"?a=yt(n):(a=B(n),s==="input-text"&&(a=a.replace(/[\r\n]/g,"")));let u=t.getAttribute(e);u!==a&&(a===null?t.removeAttribute(e):t.setAttribute(e,a)),(r?u!==a:d!==a)&&(s==="checked"&&(t.checked=n),(s==="value"||s==="input-text")&&t.value!==a&&(t.value=a)),d=a,r=!1})}function I(t,e,o){if(typeof o!="function")throw new TypeError(`weftwood: on:${e} requires an event handler`);t.addEventListener(e,o),D(()=>t.removeEventListener(e,o))}function Rt([t,e],o,s){O(()=>{let d=o()?1:0,[r,n]=s[d];t.data.endsWith(":"+d)||(ht(t,e),e.before(r(e.ownerDocument)),t.data=t.data.replace(/:[01]$/,"")+":"+d),n(N(t,e))})}function wt(t,e,o,s,d){return ft(t,()=>{let r=e(),n=new Set;for(let c of r){let a=B(o(c));if(n.has(a))throw new Error(`weftwood: duplicate list key "${a}"`);n.add(a)}return r},r=>B(o(r)),(r,n)=>{let c=n??s(t.ownerDocument).firstElementChild;return d(N(c),r),c})}var vt=`#version 300 es
`,Dt=vt+"void main(){gl_Position=vec4((gl_VertexID&1)*4-1,(gl_VertexID&2)*2-1,0,1);}",H=["u_resolution","u_pointer","u_ratio","u_time","u_motion"],St=`${vt}precision highp float;
uniform vec2 ${H[0]},${H[1]};
uniform float ${H.slice(2)};
out vec4 color;
#line 1
`,{min:Y,exp:gt,round:bt}=Math,z=new Set,xt=0;function F(t){for(;z.size>t;){let e;for(let o of z)!o.v&&o.l&&(!e||o.t<e.t)&&(e=o);if(!e)break;e.e()}}function _t(t,e,o=[],s="",d=1){let r,n,c,a,u,h,g=0,m=0,w=0,p=0,y=.5,q=.5,J=.5,Q=.5,j=0,T=0,M,C,tt,et,G=globalThis.matchMedia?.("(prefers-reduced-motion: reduce)"),k=!!G?.matches,x={v:!1,t:0,l:null,e:()=>(p=1,L(1))},W=requestAnimationFrame,U=()=>r.isContextLost(),nt=i=>r.getExtension(i),V=()=>!C&&x.v&&!document.hidden&&t.clientWidth&&t.clientHeight,rt=(i,l,f,v)=>i?.addEventListener(l,f,v),ot=(i,l,f)=>i?.removeEventListener(l,f),R=(i,l,f)=>(rt(i,l,f),D(()=>ot(i,l,f))),P=()=>{g&&cancelAnimationFrame(g),g=m=0},it=i=>{i!==!!tt&&((tt=i)?rt(globalThis,"pointermove",st,{passive:!0}):ot(globalThis,"pointermove",st))},st=i=>{if(!x.v||k)return;let l=t.getBoundingClientRect(),f=(i.clientX-l.left)/l.width,v=1-(i.clientY-l.top)/l.height;f>=0&&f<=1&&v>=0&&v<=1&&(J=f,Q=v,T=Y(1,T+.15))},L=i=>{P(),it(!1),z.delete(x),i&&r&&!U()&&(i>1&&n&&r.deleteProgram(n),x.l?.loseContext()),n=c=u=a=M=null,i>1&&(r=x.l=null)},Z=i=>{if(C=1,L(2),t.dataset.shader="failed",i){let l=i.trim(),f=l.replace(/\d+:(\d+):/g,(v,_)=>`${s}:${d+ +_-1}:`);t.dispatchEvent(new CustomEvent("weftwood:island-error",{detail:new Error(f===l?`${s}:${d}: ${l}`:f),bubbles:!0}))}},at=()=>{x.l=nt("WEBGL_lose_context"),z.add(x),a=nt("KHR_parallel_shader_compile"),n=r.createProgram();for(let[i,l]of[[35632,St+e],[35633,Dt]]){let f=r.createShader(i);if(!n||!f)return U()||Z();c||(c=f),r.shaderSource(f,l),r.compileShader(f),r.attachShader(n,f),r.deleteShader(f)}r.linkProgram(n),M=1},K=i=>{if(g=0,!V()||p||!r)return;if(M){let _=b=>r.getProgramParameter(n,b);if(a&&!_(37297))return g=W(K);if(M=0,!_(35714)){U()||Z(r.getShaderInfoLog(c)||r.getProgramInfoLog(n)||"error");return}c=null,r.useProgram(n),u=[...H,...o.map(b=>b[0])].map(b=>r.getUniformLocation(n,b)),it(!!(u[1]||u[4]))}let l=Y(devicePixelRatio||1,1.5),f=bt(t.clientWidth*l)||1,v=bt(t.clientHeight*l)||1;if((t.width!==f||t.height!==v)&&(t.width=f,t.height=v),r.viewport(0,0,f,v),!k){let _=m&&i>m?Y(.05,(i-m)/1e3):0;m=i,w+=_;let b=1-gt(-_*6);y+=(J-y)*b,q+=(Q-q)*b,j+=(T-j)*b,T*=gt(-_*1.5)}r.uniform2f(u[0],f,v),r.uniform2f(u[1],y,q),r.uniform1f(u[2],l),r.uniform1f(u[3],k?10:w),r.uniform1f(u[4],k?0:j),o.forEach((_,b)=>_[1]?r.uniform1i(u[5+b],h[b]):r.uniform1f(u[5+b],h[b])),r.drawArrays(4,0,3),et||(et=t.dataset.shader="ready"),k||(g=W(K))},S=()=>{if(V()){if(x.t=++xt,p){p===2&&(F(7),p=3,x.l?.restoreContext());return}if(!r){if(F(7),r=t.getContext("webgl2",{premultipliedAlpha:!0,antialias:!1,powerPreference:"low-power"}),!r)return Z();at()}g||(g=W(K))}},ct=()=>V()?S():P();R(t,"webglcontextlost",i=>{C||(i.preventDefault(),L(0),p===1?(p=2,x.v&&setTimeout(S)):p=3)}),R(t,"webglcontextrestored",()=>{C||(p=0,at(),F(8),S())}),R(G,"change",()=>(k=!!G.matches,P(),S())),R(document,"visibilitychange",ct);let lt=[new IntersectionObserver(i=>{let l=!!i.pop().isIntersecting;l!==x.v&&(x.v=l,l?S():(x.t=++xt,P(),F(8)))}),new ResizeObserver(ct)];lt.forEach(i=>i.observe(t)),O(()=>{h=o.map(i=>+i[2]()),k&&S()}),D(()=>{C=1,lt.forEach(i=>i.disconnect()),L(2)})}var Et=mt('<button data-w-b="3" class="draft-cell" type="button"></button>');ut("Loom",(t,e)=>{let o=$(e.Cells),s=$(E(e.Pattern)),d=$(!1),r=t,n=D,c=matchMedia("(prefers-color-scheme: dark)"),a=()=>d.set(c.matches);a(),c.addEventListener("change",a),n(()=>c.removeEventListener("change",a));let u=m=>{let w=o().map(p=>({...p,Over:m(p.ID%4,p.ID>>2,p.Over)}));o.set(w),s.set(w.reduce((p,y)=>p|(y.Over?1<<y.ID:0),0))},h=m=>u((w,p,y)=>p*4+w===m?!y:y),g=N(t);wt(g.element(4),()=>o(),m=>E(m.ID),Et,(m,w)=>{let p=()=>w();X(m.element(3),"aria-pressed",()=>pt(p().Over),"attribute"),X(m.element(3),"aria-label",()=>dt(p().Name),"attribute"),I(m.element(3),"click",(()=>h(p().ID)))}),I(g.element(5),"click",(()=>u((m,w)=>(m+w)%2===0))),I(g.element(6),"click",(()=>u((m,w)=>(m+w)%4<2))),I(g.element(7),"click",(()=>u((m,w)=>((m>>1)+(w>>1))%2===0))),_t(g.element(1),`		uniform int pattern;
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
	`,[["pattern",1,()=>s()],["dark",1,()=>d()]],"loom.weft",50)});export{dt as a,pt as b,E as c,It as d,mt as e,N as f,Mt as g,X as h,I as i,Rt as j,wt as k};
