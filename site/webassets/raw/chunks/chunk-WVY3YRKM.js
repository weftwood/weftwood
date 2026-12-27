import{a as k,b as P,d as D,e as ft,f as ut}from"/assets/chunks/chunk-TJSJJGZH.js";function yt(t){if(/[\x00-\x1f\x7f]/.test(t))return"#ZgotmplZ";t=t.replace(/^ +| +$/g,"");let n=t.match(/^([^:/?#]*):/);if(!n)return t;let o=n[1].replace(/\u0130/g,"i").toLowerCase();return["http","https","mailto","tel"].includes(o)?t:"#ZgotmplZ"}function dt(t){if(typeof t!="string"||/[\uD800-\uDFFF]/u.test(t))throw new TypeError("weftwood: expected a Unicode wire string");return t}function pt(t){if(typeof t!="boolean")throw new TypeError("weftwood: expected a wire boolean");return t}function F(t){if(!Number.isSafeInteger(t))throw new RangeError("weftwood: integer exceeds \xB1(2^53-1)");return t}function Tt(t,n,o){return F((t==="+"?n+o:t==="-"?n-o:t==="*"?n*o:t==="/"?Math.trunc(n/o):n%o)+0)}var It=new TextEncoder;var A=t=>String(t).replace(/\0/g,"\uFFFD");function wt(t){let n=new WeakMap;return o=>{let a=n.get(o);return a||(a=o.createElement("template"),a.innerHTML=t,n.set(o,a)),a.content.cloneNode(!0)}}function L(t){throw new Error(`weftwood: compiler marker mismatch (${t})`)}function B(t,n=null,o=!1){let a=new Map,d=new Map;function e(r,s){for(;r&&r!==s;r=r.nextSibling)if(r.nodeType===1){if(r.hasAttribute("data-k"))return;c(r),e(r.firstChild,null)}else if(r.nodeType===8){let p=/^w:([bto]\d+)(?::[01])?$/.exec(r.data);if(!p)continue;let[,v]=p,l=r.nextSibling;for(;l&&l!==s&&!(l.nodeType===8&&l.data==="/w:"+v);)l=l.nextSibling;(!l||l===s||d.has(v))&&L(v),d.set(v,[r,l]),r=l}}function c(r){let s=r.getAttribute("data-w-b");s!==null&&(a.has(s)&&L(s),a.set(s,r))}return n?e(t.nextSibling,n):(t.nodeType===1&&c(t),e(t.firstChild,null),o&&e(t.nextSibling,null)),{element:r=>a.get(String(r))??L(r),range:r=>d.get(r)??L(r)}}function ht(t,n){for(;t.nextSibling!==n;)t.nextSibling.remove()}function $t([t,n],o){D(()=>{let a=A(o()),d=t.nextSibling;if(a&&d?.nodeType===3&&d.nextSibling===n){d.data!==a&&(d.data=a);return}ht(t,n),a&&n.before(n.ownerDocument.createTextNode(a))})}function X(t,n,o,a){let d,e=!0;D(()=>{let c=o(),r=a==="boolean"||a==="checked",s;r?s=c?"":null:a==="url"?s=yt(c):(s=A(c),a==="input-text"&&(s=s.replace(/[\r\n]/g,"")));let p=t.getAttribute(n);p!==s&&(s===null?t.removeAttribute(n):t.setAttribute(n,s)),(e?p!==s:d!==s)&&(a==="checked"&&(t.checked=c),(a==="value"||a==="input-text")&&t.value!==s&&(t.value=s)),d=s,e=!1})}function C(t,n,o){if(typeof o!="function")throw new TypeError(`weftwood: on:${n} requires an event handler`);t.addEventListener(n,o),k(()=>t.removeEventListener(n,o))}function Pt([t,n],o,a){D(()=>{let d=o()?1:0,[e,c]=a[d];t.data.endsWith(":"+d)||(ht(t,n),n.before(e(n.ownerDocument)),t.data=t.data.replace(/:[01]$/,"")+":"+d),c(B(t,n))})}function mt(t,n,o,a,d){return ft(t,()=>{let e=n(),c=new Set;for(let r of e){let s=A(o(r));if(c.has(s))throw new Error(`weftwood: duplicate list key "${s}"`);c.add(s)}return e},e=>A(o(e)),(e,c)=>{let r=c??a(t.ownerDocument).firstElementChild;return d(B(r),e),r})}var vt=`#version 300 es
`,kt=vt+"void main(){gl_Position=vec4((gl_VertexID&1)*4-1,(gl_VertexID&2)*2-1,0,1);}",z=["u_resolution","u_pointer","u_ratio","u_time","u_motion"],Et=`${vt}precision highp float;
uniform vec2 ${z[0]},${z[1]};
uniform float ${z.slice(2)};
out vec4 color;
#line 1
`,{min:Y,exp:gt,round:xt}=Math,q=new Set,bt=0;function H(t){for(;q.size>t;){let n;for(let o of q)!o.v&&o.l&&(!n||o.t<n.t)&&(n=o);if(!n)break;n.e()}}function _t(t,n,o=[],a="",d=1){let e,c,r,s,p,v,l=0,h=0,m=0,w=0,y=.5,N=.5,J=.5,Q=.5,j=0,M=0,R,O,tt,et,G=globalThis.matchMedia?.("(prefers-reduced-motion: reduce)"),S=!!G?.matches,x={v:!1,t:0,l:null,e:()=>(w=1,$(1))},W=requestAnimationFrame,U=()=>e.isContextLost(),nt=i=>e.getExtension(i),V=()=>!O&&x.v&&!document.hidden&&t.clientWidth&&t.clientHeight,ot=(i,f,u,b)=>i?.addEventListener(f,u,b),rt=(i,f,u)=>i?.removeEventListener(f,u),T=(i,f,u)=>(ot(i,f,u),k(()=>rt(i,f,u))),I=()=>{l&&cancelAnimationFrame(l),l=h=0},it=i=>{i!==!!tt&&((tt=i)?ot(globalThis,"pointermove",st,{passive:!0}):rt(globalThis,"pointermove",st))},st=i=>{if(!x.v||S)return;let f=t.getBoundingClientRect(),u=(i.clientX-f.left)/f.width,b=1-(i.clientY-f.top)/f.height;u>=0&&u<=1&&b>=0&&b<=1&&(J=u,Q=b,M=Y(1,M+.15))},$=i=>{I(),it(!1),q.delete(x),i&&e&&!U()&&(i>1&&c&&e.deleteProgram(c),x.l?.loseContext()),c=r=p=s=R=null,i>1&&(e=x.l=null)},Z=i=>{if(O=1,$(2),t.dataset.shader="failed",i){let f=i.trim(),u=f.replace(/\d+:(\d+):/g,(b,_)=>`${a}:${d+ +_-1}:`);t.dispatchEvent(new CustomEvent("weftwood:island-error",{detail:new Error(u===f?`${a}:${d}: ${f}`:u),bubbles:!0}))}},at=()=>{x.l=nt("WEBGL_lose_context"),q.add(x),s=nt("KHR_parallel_shader_compile"),c=e.createProgram();for(let[i,f]of[[35632,Et+n],[35633,kt]]){let u=e.createShader(i);if(!c||!u)return U()||Z();r||(r=u),e.shaderSource(u,f),e.compileShader(u),e.attachShader(c,u),e.deleteShader(u)}e.linkProgram(c),R=1},K=i=>{if(l=0,!V()||w||!e)return;if(R){let _=g=>e.getProgramParameter(c,g);if(s&&!_(37297))return l=W(K);if(R=0,!_(35714)){U()||Z(e.getShaderInfoLog(r)||e.getProgramInfoLog(c)||"error");return}r=null,e.useProgram(c),p=[...z,...o.map(g=>g[0])].map(g=>e.getUniformLocation(c,g)),it(!!(p[1]||p[4]))}let f=Y(devicePixelRatio||1,1.5),u=xt(t.clientWidth*f)||1,b=xt(t.clientHeight*f)||1;if((t.width!==u||t.height!==b)&&(t.width=u,t.height=b),e.viewport(0,0,u,b),!S){let _=h&&i>h?Y(.05,(i-h)/1e3):0;h=i,m+=_;let g=1-gt(-_*6);y+=(J-y)*g,N+=(Q-N)*g,j+=(M-j)*g,M*=gt(-_*1.5)}e.uniform2f(p[0],u,b),e.uniform2f(p[1],y,N),e.uniform1f(p[2],f),e.uniform1f(p[3],S?10:m),e.uniform1f(p[4],S?0:j),o.forEach((_,g)=>_[1]?e.uniform1i(p[5+g],v[g]):e.uniform1f(p[5+g],v[g])),e.drawArrays(4,0,3),et||(et=t.dataset.shader="ready"),S||(l=W(K))},E=()=>{if(V()){if(x.t=++bt,w){w===2&&(H(7),w=3,x.l?.restoreContext());return}if(!e){if(H(7),e=t.getContext("webgl2",{premultipliedAlpha:!0,antialias:!1,powerPreference:"low-power"}),!e)return Z();at()}l||(l=W(K))}},ct=()=>V()?E():I();T(t,"webglcontextlost",i=>{O||(i.preventDefault(),$(0),w===1?(w=2,x.v&&setTimeout(E)):w=3)}),T(t,"webglcontextrestored",()=>{O||(w=0,at(),H(8),E())}),T(G,"change",()=>(S=!!G.matches,I(),E())),T(document,"visibilitychange",ct);let lt=[new IntersectionObserver(i=>{let f=!!i.pop().isIntersecting;f!==x.v&&(x.v=f,f?E():(x.t=++bt,I(),H(8)))}),new ResizeObserver(ct)];lt.forEach(i=>i.observe(t)),D(()=>{v=o.map(i=>+i[2]()),S&&E()}),k(()=>{O=1,lt.forEach(i=>i.disconnect()),$(2)})}var Ot=wt('<button data-w-b="3" class="draft-cell" type="button"></button>');ut("Loom",(t,n)=>{let o=P(n.Cells),a=P(F(n.Pattern)),d=P(!1),e=t,c=k,r=matchMedia("(prefers-color-scheme: dark)"),s=()=>d.set(r.matches);s(),r.addEventListener("change",s),c(()=>r.removeEventListener("change",s));let p=h=>{let m=o().map(w=>({...w,Over:h(w.ID%4,w.ID>>2,w.Over)}));o.set(m),a.set(m.reduce((w,y)=>w|(y.Over?1<<y.ID:0),0))},v=h=>p((m,w,y)=>w*4+m===h?!y:y),l=B(t);mt(l.element(4),()=>o(),h=>F(h.ID),Ot,(h,m)=>{let w=()=>m();X(h.element(3),"aria-pressed",()=>pt(w().Over),"attribute"),X(h.element(3),"aria-label",()=>dt(w().Name),"attribute"),C(h.element(3),"click",(()=>v(w().ID)))}),C(l.element(5),"click",(()=>p((h,m)=>(h+m)%2===0))),C(l.element(6),"click",(()=>p((h,m)=>(h+m)%4<2))),C(l.element(7),"click",(()=>p((h,m)=>((h>>1)+(m>>1))%2===0))),_t(l.element(1),`		uniform int pattern;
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
	`,[["pattern",1,()=>a()],["dark",1,()=>d()]],"loom.weft",50)});export{dt as a,pt as b,F as c,Tt as d,wt as e,B as f,$t as g,X as h,C as i,Pt as j,mt as k};
