import{a as S,b as L,d as E,e as ft,f as ut}from"/assets/chunks/chunk-XIVPCPHJ.js";function yt(t){if(/[\x00-\x1f\x7f]/.test(t))return"#ZgotmplZ";t=t.replace(/^ +| +$/g,"");let e=t.match(/^([^:/?#]*):/);if(!e)return t;let o=e[1].replace(/\u0130/g,"i").toLowerCase();return["http","https","mailto","tel"].includes(o)?t:"#ZgotmplZ"}function dt(t){if(typeof t!="string"||/[\uD800-\uDFFF]/u.test(t))throw new TypeError("weftwood: expected a Unicode wire string");return t}function mt(t){if(typeof t!="boolean")throw new TypeError("weftwood: expected a wire boolean");return t}function O(t){if(!Number.isSafeInteger(t))throw new RangeError("weftwood: integer exceeds \xB1(2^53-1)");return t}function Tt(t,e,o){switch(e=BigInt(e),o=BigInt(o),t){case"+":return O(Number(e+o));case"-":return O(Number(e-o));case"*":return O(Number(e*o));case"/":return Number(e/o);case"%":return Number(e%o)}}var It=new TextEncoder;var A=t=>String(t).replace(/\0/g,"\uFFFD");function pt(t){let e=new WeakMap;return o=>{let s=e.get(o);return s||(s=o.createElement("template"),s.innerHTML=t,e.set(o,s)),s.content.cloneNode(!0)}}function B(t){throw new Error(`weftwood: compiler marker mismatch (${t})`)}function N(t,e=null){let o=new Map,s=new Map;function d(n,l){for(;n&&n!==l;n=n.nextSibling)if(n.nodeType===1)n.hasAttribute("data-k")||(r(n),d(n.firstChild,null));else if(n.nodeType===8){let a=/^w:([bto]\d+)(?::[01])?$/.exec(n.data);if(!a)continue;let[,u]=a,w=n.nextSibling;for(;w&&w!==l&&!(w.nodeType===8&&w.data==="/w:"+u);)w=w.nextSibling;(!w||w===l||s.has(u))&&B(u),s.set(u,[n,w]),n=w}}function r(n){let l=n.getAttribute("data-w-b");l!==null&&(o.has(l)&&B(l),o.set(l,n))}return e?d(t.nextSibling,e):(t.nodeType===1&&r(t),d(t.firstChild,null)),{element:n=>o.get(String(n))??B(n),range:n=>s.get(n)??B(n)}}function wt(t,e){for(;t.nextSibling!==e;)t.nextSibling.remove()}function Rt([t,e],o){E(()=>{let s=A(o()),d=t.nextSibling;if(s&&d?.nodeType===3&&d.nextSibling===e){d.data!==s&&(d.data=s);return}wt(t,e),s&&e.before(e.ownerDocument.createTextNode(s))})}function X(t,e,o,s){let d,r=!0;E(()=>{let n=o(),l=s==="boolean"||s==="checked",a;l?a=n?"":null:s==="url"?a=yt(n):(a=A(n),s==="input-text"&&(a=a.replace(/[\r\n]/g,"")));let u=t.getAttribute(e);u!==a&&(a===null?t.removeAttribute(e):t.setAttribute(e,a)),(r?u!==a:d!==a)&&(s==="checked"&&(t.checked=n),(s==="value"||s==="input-text")&&t.value!==a&&(t.value=a)),d=a,r=!1})}function T(t,e,o){if(typeof o!="function")throw new TypeError(`weftwood: on:${e} requires an event handler`);t.addEventListener(e,o),S(()=>t.removeEventListener(e,o))}function Mt([t,e],o,s){E(()=>{let d=o()?1:0,[r,n]=s[d];t.data.endsWith(":"+d)||(wt(t,e),e.before(r(e.ownerDocument)),t.data=t.data.replace(/:[01]$/,"")+":"+d),n(N(t,e))})}function ht(t,e,o,s,d){return ft(t,()=>{let r=e(),n=new Set;for(let l of r){let a=A(o(l));if(n.has(a))throw new Error(`weftwood: duplicate list key "${a}"`);n.add(a)}return r},r=>A(o(r)),(r,n)=>{let l=n??s(t.ownerDocument).firstElementChild;return d(N(l),r),l})}var vt=`#version 300 es
`,St=vt+"void main(){gl_Position=vec4((gl_VertexID&1)*4-1,(gl_VertexID&2)*2-1,0,1);}",H=["u_resolution","u_pointer","u_ratio","u_time","u_motion"],kt=`${vt}precision highp float;
uniform vec2 ${H[0]},${H[1]};
uniform float ${H.slice(2)};
out vec4 color;
#line 1
`,{min:Y,exp:gt,round:bt}=Math,z=new Set,xt=0;function F(t){for(;z.size>t;){let e;for(let o of z)!o.v&&o.l&&(!e||o.t<e.t)&&(e=o);if(!e)break;e.e()}}function _t(t,e,o=[],s="",d=1){let r,n,l,a,u,w,g=0,p=0,h=0,m=0,y=.5,j=.5,J=.5,Q=.5,q=0,I=0,R,C,tt,et,G=globalThis.matchMedia?.("(prefers-reduced-motion: reduce)"),D=!!G?.matches,x={v:!1,t:0,l:null,e:()=>(m=1,$(1))},W=requestAnimationFrame,U=()=>r.isContextLost(),nt=i=>r.getExtension(i),Z=()=>!C&&x.v&&!document.hidden&&t.clientWidth&&t.clientHeight,rt=(i,c,f,v)=>i?.addEventListener(c,f,v),ot=(i,c,f)=>i?.removeEventListener(c,f),M=(i,c,f)=>(rt(i,c,f),S(()=>ot(i,c,f))),P=()=>{g&&cancelAnimationFrame(g),g=p=0},it=i=>{i!==!!tt&&((tt=i)?rt(globalThis,"pointermove",st,{passive:!0}):ot(globalThis,"pointermove",st))},st=i=>{if(!x.v||D)return;let c=t.getBoundingClientRect(),f=(i.clientX-c.left)/c.width,v=1-(i.clientY-c.top)/c.height;f>=0&&f<=1&&v>=0&&v<=1&&(J=f,Q=v,I=Y(1,I+.15))},$=i=>{P(),it(!1),z.delete(x),i&&r&&!U()&&(i>1&&n&&r.deleteProgram(n),x.l?.loseContext()),n=l=u=a=R=null,i>1&&(r=x.l=null)},V=i=>{if(C=1,$(2),t.dataset.shader="failed",i){let c=i.trim(),f=c.replace(/\d+:(\d+):/g,(v,_)=>`${s}:${d+ +_-1}:`);t.dispatchEvent(new CustomEvent("weftwood:island-error",{detail:new Error(f===c?`${s}:${d}: ${c}`:f),bubbles:!0}))}},at=()=>{x.l=nt("WEBGL_lose_context"),z.add(x),a=nt("KHR_parallel_shader_compile"),n=r.createProgram();for(let[i,c]of[[35632,kt+e],[35633,St]]){let f=r.createShader(i);if(!n||!f)return U()||V();l||(l=f),r.shaderSource(f,c),r.compileShader(f),r.attachShader(n,f),r.deleteShader(f)}r.linkProgram(n),R=1},K=i=>{if(g=0,!Z()||m||!r)return;if(R){let _=b=>r.getProgramParameter(n,b);if(a&&!_(37297))return g=W(K);if(R=0,!_(35714)){U()||V(r.getShaderInfoLog(l)||r.getProgramInfoLog(n)||"error");return}l=null,r.useProgram(n),u=[...H,...o.map(b=>b[0])].map(b=>r.getUniformLocation(n,b)),it(!!(u[1]||u[4]))}let c=Y(devicePixelRatio||1,1.5),f=bt(t.clientWidth*c)||1,v=bt(t.clientHeight*c)||1;if((t.width!==f||t.height!==v)&&(t.width=f,t.height=v),r.viewport(0,0,f,v),!D){let _=p&&i>p?Y(.05,(i-p)/1e3):0;p=i,h+=_;let b=1-gt(-_*6);y+=(J-y)*b,j+=(Q-j)*b,q+=(I-q)*b,I*=gt(-_*1.5)}r.uniform2f(u[0],f,v),r.uniform2f(u[1],y,j),r.uniform1f(u[2],c),r.uniform1f(u[3],D?10:h),r.uniform1f(u[4],D?0:q),o.forEach((_,b)=>_[1]?r.uniform1i(u[5+b],w[b]):r.uniform1f(u[5+b],w[b])),r.drawArrays(4,0,3),et||(et=t.dataset.shader="ready"),D||(g=W(K))},k=()=>{if(Z()){if(x.t=++xt,m){m===2&&(F(7),m=3,x.l?.restoreContext());return}if(!r){if(F(7),r=t.getContext("webgl2",{premultipliedAlpha:!0,antialias:!1,powerPreference:"low-power"}),!r)return V();at()}g||(g=W(K))}},lt=()=>Z()?k():P();M(t,"webglcontextlost",i=>{C||(i.preventDefault(),$(0),m===1?(m=2,x.v&&setTimeout(k)):m=3)}),M(t,"webglcontextrestored",()=>{C||(m=0,at(),F(8),k())}),M(G,"change",()=>(D=!!G.matches,P(),k())),M(document,"visibilitychange",lt);let ct=[new IntersectionObserver(i=>{let c=!!i.pop().isIntersecting;c!==x.v&&(x.v=c,c?k():(x.t=++xt,P(),F(8)))}),new ResizeObserver(lt)];ct.forEach(i=>i.observe(t)),E(()=>{w=o.map(i=>+i[2]()),D&&k()}),S(()=>{C=1,ct.forEach(i=>i.disconnect()),$(2)})}var Ot=pt('<button data-w-b="3" class="draft-cell" type="button"></button>');ut("Loom",(t,e)=>{let o=L(e.Cells),s=L(O(e.Pattern)),d=L(!1),r=t,n=S,l=matchMedia("(prefers-color-scheme: dark)"),a=()=>d.set(l.matches);a(),l.addEventListener("change",a),n(()=>l.removeEventListener("change",a));let u=p=>{let h=o().map(m=>({...m,Over:p(m.ID%4,m.ID>>2,m.Over)}));o.set(h),s.set(h.reduce((m,y)=>m|(y.Over?1<<y.ID:0),0))},w=p=>u((h,m,y)=>m*4+h===p?!y:y),g=N(t);ht(g.element(4),()=>o(),p=>O(p.ID),Ot,(p,h)=>{let m=()=>h();X(p.element(3),"aria-pressed",()=>mt(m().Over),"attribute"),X(p.element(3),"aria-label",()=>dt(m().Name),"attribute"),T(p.element(3),"click",(()=>w(m().ID)))}),T(g.element(5),"click",(()=>u((p,h)=>(p+h)%2===0))),T(g.element(6),"click",(()=>u((p,h)=>(p+h)%4<2))),T(g.element(7),"click",(()=>u((p,h)=>((p>>1)+(h>>1))%2===0))),_t(g.element(1),`		uniform int pattern;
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
	`,[["pattern",1,()=>s()],["dark",1,()=>d()]],"loom.weft",50)});export{dt as a,mt as b,O as c,Tt as d,pt as e,N as f,Rt as g,X as h,T as i,Mt as j,ht as k};
