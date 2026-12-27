import{a as k,b as L,d as E,e as ft,f as ut}from"/assets/chunks/chunk-Z6CETGRD.js";function yt(t){if(/[\x00-\x1f\x7f]/.test(t))return"#ZgotmplZ";t=t.replace(/^ +| +$/g,"");let e=t.match(/^([^:/?#]*):/);if(!e)return t;let o=e[1].replace(/\u0130/g,"i").toLowerCase();return["http","https","mailto","tel"].includes(o)?t:"#ZgotmplZ"}function dt(t){if(typeof t!="string"||/[\uD800-\uDFFF]/u.test(t))throw new TypeError("weftwood: expected a Unicode wire string");return t}function pt(t){if(typeof t!="boolean")throw new TypeError("weftwood: expected a wire boolean");return t}function O(t){if(!Number.isSafeInteger(t))throw new RangeError("weftwood: integer exceeds \xB1(2^53-1)");return t}function Mt(t,e,o){switch(e=BigInt(e),o=BigInt(o),t){case"+":return O(Number(e+o));case"-":return O(Number(e-o));case"*":return O(Number(e*o));case"/":return Number(e/o);case"%":return Number(e%o)}}var Rt=new TextEncoder;var B=t=>String(t).replace(/\0/g,"\uFFFD");function mt(t){let e=new WeakMap;return o=>{let c=e.get(o);return c||(c=o.createElement("template"),c.innerHTML=t,e.set(o,c)),c.content.cloneNode(!0)}}function A(t){throw new Error(`weftwood: compiler marker mismatch (${t})`)}function N(t,e=null,o=!1){let c=new Map,d=new Map;function n(r,s){for(;r&&r!==s;r=r.nextSibling)if(r.nodeType===1){if(r.hasAttribute("data-k"))return;a(r),n(r.firstChild,null)}else if(r.nodeType===8){let p=/^w:([bto]\d+)(?::[01])?$/.exec(r.data);if(!p)continue;let[,v]=p,l=r.nextSibling;for(;l&&l!==s&&!(l.nodeType===8&&l.data==="/w:"+v);)l=l.nextSibling;(!l||l===s||d.has(v))&&A(v),d.set(v,[r,l]),r=l}}function a(r){let s=r.getAttribute("data-w-b");s!==null&&(c.has(s)&&A(s),c.set(s,r))}return e?n(t.nextSibling,e):(t.nodeType===1&&a(t),n(t.firstChild,null),o&&n(t.nextSibling,null)),{element:r=>c.get(String(r))??A(r),range:r=>d.get(r)??A(r)}}function ht(t,e){for(;t.nextSibling!==e;)t.nextSibling.remove()}function Pt([t,e],o){E(()=>{let c=B(o()),d=t.nextSibling;if(c&&d?.nodeType===3&&d.nextSibling===e){d.data!==c&&(d.data=c);return}ht(t,e),c&&e.before(e.ownerDocument.createTextNode(c))})}function X(t,e,o,c){let d,n=!0;E(()=>{let a=o(),r=c==="boolean"||c==="checked",s;r?s=a?"":null:c==="url"?s=yt(a):(s=B(a),c==="input-text"&&(s=s.replace(/[\r\n]/g,"")));let p=t.getAttribute(e);p!==s&&(s===null?t.removeAttribute(e):t.setAttribute(e,s)),(n?p!==s:d!==s)&&(c==="checked"&&(t.checked=a),(c==="value"||c==="input-text")&&t.value!==s&&(t.value=s)),d=s,n=!1})}function T(t,e,o){if(typeof o!="function")throw new TypeError(`weftwood: on:${e} requires an event handler`);t.addEventListener(e,o),k(()=>t.removeEventListener(e,o))}function $t([t,e],o,c){E(()=>{let d=o()?1:0,[n,a]=c[d];t.data.endsWith(":"+d)||(ht(t,e),e.before(n(e.ownerDocument)),t.data=t.data.replace(/:[01]$/,"")+":"+d),a(N(t,e))})}function wt(t,e,o,c,d){return ft(t,()=>{let n=e(),a=new Set;for(let r of n){let s=B(o(r));if(a.has(s))throw new Error(`weftwood: duplicate list key "${s}"`);a.add(s)}return n},n=>B(o(n)),(n,a)=>{let r=a??c(t.ownerDocument).firstElementChild;return d(N(r),n),r})}var vt=`#version 300 es
`,kt=vt+"void main(){gl_Position=vec4((gl_VertexID&1)*4-1,(gl_VertexID&2)*2-1,0,1);}",H=["u_resolution","u_pointer","u_ratio","u_time","u_motion"],Dt=`${vt}precision highp float;
uniform vec2 ${H[0]},${H[1]};
uniform float ${H.slice(2)};
out vec4 color;
#line 1
`,{min:Y,exp:gt,round:bt}=Math,z=new Set,xt=0;function F(t){for(;z.size>t;){let e;for(let o of z)!o.v&&o.l&&(!e||o.t<e.t)&&(e=o);if(!e)break;e.e()}}function _t(t,e,o=[],c="",d=1){let n,a,r,s,p,v,l=0,h=0,w=0,m=0,y=.5,q=.5,J=.5,Q=.5,j=0,I=0,M,C,tt,et,G=globalThis.matchMedia?.("(prefers-reduced-motion: reduce)"),S=!!G?.matches,b={v:!1,t:0,l:null,e:()=>(m=1,$(1))},W=requestAnimationFrame,U=()=>n.isContextLost(),nt=i=>n.getExtension(i),V=()=>!C&&b.v&&!document.hidden&&t.clientWidth&&t.clientHeight,ot=(i,f,u,x)=>i?.addEventListener(f,u,x),rt=(i,f,u)=>i?.removeEventListener(f,u),R=(i,f,u)=>(ot(i,f,u),k(()=>rt(i,f,u))),P=()=>{l&&cancelAnimationFrame(l),l=h=0},it=i=>{i!==!!tt&&((tt=i)?ot(globalThis,"pointermove",st,{passive:!0}):rt(globalThis,"pointermove",st))},st=i=>{if(!b.v||S)return;let f=t.getBoundingClientRect(),u=(i.clientX-f.left)/f.width,x=1-(i.clientY-f.top)/f.height;u>=0&&u<=1&&x>=0&&x<=1&&(J=u,Q=x,I=Y(1,I+.15))},$=i=>{P(),it(!1),z.delete(b),i&&n&&!U()&&(i>1&&a&&n.deleteProgram(a),b.l?.loseContext()),a=r=p=s=M=null,i>1&&(n=b.l=null)},Z=i=>{if(C=1,$(2),t.dataset.shader="failed",i){let f=i.trim(),u=f.replace(/\d+:(\d+):/g,(x,_)=>`${c}:${d+ +_-1}:`);t.dispatchEvent(new CustomEvent("weftwood:island-error",{detail:new Error(u===f?`${c}:${d}: ${f}`:u),bubbles:!0}))}},ct=()=>{b.l=nt("WEBGL_lose_context"),z.add(b),s=nt("KHR_parallel_shader_compile"),a=n.createProgram();for(let[i,f]of[[35632,Dt+e],[35633,kt]]){let u=n.createShader(i);if(!a||!u)return U()||Z();r||(r=u),n.shaderSource(u,f),n.compileShader(u),n.attachShader(a,u),n.deleteShader(u)}n.linkProgram(a),M=1},K=i=>{if(l=0,!V()||m||!n)return;if(M){let _=g=>n.getProgramParameter(a,g);if(s&&!_(37297))return l=W(K);if(M=0,!_(35714)){U()||Z(n.getShaderInfoLog(r)||n.getProgramInfoLog(a)||"error");return}r=null,n.useProgram(a),p=[...H,...o.map(g=>g[0])].map(g=>n.getUniformLocation(a,g)),it(!!(p[1]||p[4]))}let f=Y(devicePixelRatio||1,1.5),u=bt(t.clientWidth*f)||1,x=bt(t.clientHeight*f)||1;if((t.width!==u||t.height!==x)&&(t.width=u,t.height=x),n.viewport(0,0,u,x),!S){let _=h&&i>h?Y(.05,(i-h)/1e3):0;h=i,w+=_;let g=1-gt(-_*6);y+=(J-y)*g,q+=(Q-q)*g,j+=(I-j)*g,I*=gt(-_*1.5)}n.uniform2f(p[0],u,x),n.uniform2f(p[1],y,q),n.uniform1f(p[2],f),n.uniform1f(p[3],S?10:w),n.uniform1f(p[4],S?0:j),o.forEach((_,g)=>_[1]?n.uniform1i(p[5+g],v[g]):n.uniform1f(p[5+g],v[g])),n.drawArrays(4,0,3),et||(et=t.dataset.shader="ready"),S||(l=W(K))},D=()=>{if(V()){if(b.t=++xt,m){m===2&&(F(7),m=3,b.l?.restoreContext());return}if(!n){if(F(7),n=t.getContext("webgl2",{premultipliedAlpha:!0,antialias:!1,powerPreference:"low-power"}),!n)return Z();ct()}l||(l=W(K))}},at=()=>V()?D():P();R(t,"webglcontextlost",i=>{C||(i.preventDefault(),$(0),m===1?(m=2,b.v&&setTimeout(D)):m=3)}),R(t,"webglcontextrestored",()=>{C||(m=0,ct(),F(8),D())}),R(G,"change",()=>(S=!!G.matches,P(),D())),R(document,"visibilitychange",at);let lt=[new IntersectionObserver(i=>{let f=!!i.pop().isIntersecting;f!==b.v&&(b.v=f,f?D():(b.t=++xt,P(),F(8)))}),new ResizeObserver(at)];lt.forEach(i=>i.observe(t)),E(()=>{v=o.map(i=>+i[2]()),S&&D()}),k(()=>{C=1,lt.forEach(i=>i.disconnect()),$(2)})}var Ot=mt('<button data-w-b="3" class="draft-cell" type="button"></button>');ut("Loom",(t,e)=>{let o=L(e.Cells),c=L(O(e.Pattern)),d=L(!1),n=t,a=k,r=matchMedia("(prefers-color-scheme: dark)"),s=()=>d.set(r.matches);s(),r.addEventListener("change",s),a(()=>r.removeEventListener("change",s));let p=h=>{let w=o().map(m=>({...m,Over:h(m.ID%4,m.ID>>2,m.Over)}));o.set(w),c.set(w.reduce((m,y)=>m|(y.Over?1<<y.ID:0),0))},v=h=>p((w,m,y)=>m*4+w===h?!y:y),l=N(t);wt(l.element(4),()=>o(),h=>O(h.ID),Ot,(h,w)=>{let m=()=>w();X(h.element(3),"aria-pressed",()=>pt(m().Over),"attribute"),X(h.element(3),"aria-label",()=>dt(m().Name),"attribute"),T(h.element(3),"click",(()=>v(m().ID)))}),T(l.element(5),"click",(()=>p((h,w)=>(h+w)%2===0))),T(l.element(6),"click",(()=>p((h,w)=>(h+w)%4<2))),T(l.element(7),"click",(()=>p((h,w)=>((h>>1)+(w>>1))%2===0))),_t(l.element(1),`		uniform int pattern;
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
	`,[["pattern",1,()=>c()],["dark",1,()=>d()]],"loom.weft",50)});export{dt as a,pt as b,O as c,Mt as d,mt as e,N as f,Pt as g,X as h,T as i,$t as j,wt as k};
