import{a as k,b as P,d as D,e as ct,f as lt}from"/assets/chunks/chunk-RENNSEZ3.js";function vt(t){if(/[\x00-\x1f\x7f]/.test(t))return"#ZgotmplZ";t=t.replace(/^ +| +$/g,"");let e=t.match(/^([^:/?#]*):/);if(!e)return t;let o=e[1].replace(/\u0130/g,"i").toLowerCase();return["http","https","mailto","tel"].includes(o)?t:"#ZgotmplZ"}function ft(t){if(typeof t!="string"||/[\uD800-\uDFFF]/u.test(t))throw new TypeError("weftwood: expected a Unicode wire string");return t}function ut(t){if(typeof t!="boolean")throw new TypeError("weftwood: expected a wire boolean");return t}function A(t){if(!Number.isSafeInteger(t))throw new RangeError("weftwood: integer exceeds \xB1(2^53-1)");return t}function Mt(t,e,o){return A((t==="+"?e+o:t==="-"?e-o:t==="*"?e*o:t==="/"?Math.trunc(e/o):e%o)+0)}var K=t=>String(t).replace(/\0/g,"\uFFFD");function dt(t){let e=new WeakMap;return o=>{let i=e.get(o);return i||(i=o.createElement("template"),i.innerHTML=t,e.set(o,i)),i.content.cloneNode(!0)}}function $(t){throw new Error(`weftwood: compiler marker mismatch (${t})`)}function F(t,e=null,o=!1){let i=new Map,f=new Map;function n(r,a){for(;r&&r!==a;r=r.nextSibling)if(r.nodeType===1){if(r.hasAttribute("data-k"))return;c(r),n(r.firstChild,null)}else if(r.nodeType===8){let u=/^w:([bto]\d+)(?::[01])?$/.exec(r.data);if(!u)continue;let[,b]=u,l=r.nextSibling;for(;l&&l!==a&&!(l.nodeType===8&&l.data==="/w:"+b);)l=l.nextSibling;(!l||l===a||f.has(b))&&$(b),f.set(b,[r,l]),r=l}}function c(r){let a=r.getAttribute("data-w-b");a!==null&&(i.has(a)&&$(a),i.set(a,r))}return e?n(t.nextSibling,e):(t.nodeType===1&&c(t),n(t.firstChild,null),o&&n(t.nextSibling,null)),{element:r=>i.get(String(r))??$(r),range:r=>f.get(r)??$(r)}}function pt(t,e){for(;t.nextSibling!==e;)t.nextSibling.remove()}function Rt([t,e],o){D(()=>{let i=K(o()),f=t.nextSibling;if(i&&f?.nodeType===3&&f.nextSibling===e){f.data!==i&&(f.data=i);return}pt(t,e),i&&e.before(e.ownerDocument.createTextNode(i))})}function X(t,e,o,i){let f,n=!0;D(()=>{let c=o(),r=i==="boolean"||i==="checked",a;r?a=c?"":null:i==="url"?a=vt(c):(a=K(c),i==="input-text"&&(a=a.replace(/[\r\n]/g,"")));let u=t.getAttribute(e);u!==a&&(a===null?t.removeAttribute(e):t.setAttribute(e,a)),(n?u!==a:f!==a)&&(i==="checked"&&(t.checked=c),(i==="value"||i==="input-text")&&t.value!==a&&(t.value=a)),f=a,n=!1})}function C(t,e,o){if(typeof o!="function")throw new TypeError(`weftwood: on:${e} requires an event handler`);t.addEventListener(e,o),k(()=>t.removeEventListener(e,o))}function It([t,e],o,i){D(()=>{let f=o()?1:0,[n,c]=i[f];t.data.endsWith(":"+f)||(pt(t,e),e.before(n(e.ownerDocument)),t.data=t.data.replace(/:[01]$/,"")+":"+f),c(F(t,e))})}function wt(t,e,o,i,f){return ct(t,e,n=>K(o(n)),(n,c)=>{let r=c??i(t.ownerDocument).firstElementChild;return f(F(r),n),r})}var xt=`#version 300 es
`,yt=xt+"void main(){gl_Position=vec4((gl_VertexID&1)*4-1,(gl_VertexID&2)*2-1,0,1);}",H=["u_resolution","u_pointer","u_ratio","u_time","u_motion"],St=`${xt}precision highp float;
uniform vec2 ${H[0]},${H[1]};
uniform float ${H.slice(2)};
out vec4 color;
#line 1
`,{min:Y,exp:ht,round:mt}=Math,z=new Set,gt=0;function B(t){for(;z.size>t;){let e;for(let o of z)!o.v&&o.l&&(!e||o.t<e.t)&&(e=o);if(!e)break;e.e()}}function bt(t,e,o=[],i="",f=1){let n,c,r,a,u,b,l=0,p=0,m=0,d=0,_=.5,q=.5,J=.5,Q=.5,N=0,M=0,R,O,tt,et,j=matchMedia("(prefers-reduced-motion: reduce)"),S=j.matches,x={v:!1,t:0,l:null,e:()=>(d=1,T(1))},G=requestAnimationFrame,W=()=>n.isContextLost(),nt=s=>n.getExtension(s),U=()=>!O&&x.v&&!document.hidden&&t.clientWidth&&t.clientHeight,I=(s,w,h)=>(s.addEventListener(w,h),k(()=>s.removeEventListener(w,h))),L=()=>{l&&cancelAnimationFrame(l),l=p=0},ot=s=>{s!==!!tt&&((tt=s)?addEventListener("pointermove",rt,{passive:!0}):removeEventListener("pointermove",rt))},rt=s=>{if(!x.v||S)return;let w=t.getBoundingClientRect(),h=(s.clientX-w.left)/w.width,y=1-(s.clientY-w.top)/w.height;h>=0&&h<=1&&y>=0&&y<=1&&(J=h,Q=y,M=Y(1,M+.15))},T=s=>{L(),ot(!1),z.delete(x),s&&n&&!W()&&(s>1&&c&&n.deleteProgram(c),x.l?.loseContext()),c=r=u=a=R=null,s>1&&(n=x.l=null)},V=s=>{if(O=1,T(2),t.dataset.shader="failed",s){let w=s.trim(),h=w.replace(/\d+:(\d+):/g,(y,v)=>`${i}:${f+ +v-1}:`);t.dispatchEvent(new CustomEvent("weftwood:island-error",{detail:new Error(h===w?`${i}:${f}: ${w}`:h),bubbles:!0}))}},it=()=>{x.l=nt("WEBGL_lose_context"),z.add(x),a=nt("KHR_parallel_shader_compile"),c=n.createProgram();for(let[s,w]of[[35632,St+e],[35633,yt]]){let h=n.createShader(s);if(!c||!h)return W()||V();r||(r=h),n.shaderSource(h,w),n.compileShader(h),n.attachShader(c,h),n.deleteShader(h)}n.linkProgram(c),R=1},Z=s=>{if(l=0,!U()||d||!n)return;if(R){let v=g=>n.getProgramParameter(c,g);if(a&&!v(37297))return l=G(Z);if(R=0,!v(35714)){W()||V(n.getShaderInfoLog(r)||n.getProgramInfoLog(c)||"error");return}r=null,n.useProgram(c),u=[...H,...o.map(g=>g[0])].map(g=>n.getUniformLocation(c,g)),ot(!!(u[1]||u[4]))}let w=Y(devicePixelRatio||1,1.5),h=mt(t.clientWidth*w)||1,y=mt(t.clientHeight*w)||1;if((t.width!==h||t.height!==y)&&(t.width=h,t.height=y),n.viewport(0,0,h,y),!S){let v=p&&s>p?Y(.05,(s-p)/1e3):0;p=s,m+=v;let g=1-ht(-v*6);_+=(J-_)*g,q+=(Q-q)*g,N+=(M-N)*g,M*=ht(-v*1.5)}n.uniform2f(u[0],h,y),n.uniform2f(u[1],_,q),n.uniform1f(u[2],w),n.uniform1f(u[3],S?10:m),n.uniform1f(u[4],S?0:N),o.forEach((v,g)=>v[1]?n.uniform1i(u[5+g],b[g]):n.uniform1f(u[5+g],b[g])),n.drawArrays(4,0,3),et||(et=t.dataset.shader="ready"),S||(l=G(Z))},E=()=>{if(U()){if(x.t=++gt,d){d===2&&(B(7),d=3,x.l?.restoreContext());return}if(!n){if(B(7),n=t.getContext("webgl2",{premultipliedAlpha:!0,antialias:!1,powerPreference:"low-power"}),!n)return V();it()}l||(l=G(Z))}},st=()=>U()?E():L();I(t,"webglcontextlost",s=>{O||(s.preventDefault(),T(0),d===1?(d=2,x.v&&setTimeout(E)):d=3)}),I(t,"webglcontextrestored",()=>{O||(d=0,it(),B(8),E())}),I(j,"change",()=>(S=j.matches,L(),E())),I(document,"visibilitychange",st);let at=[new IntersectionObserver(s=>{let w=!!s.pop().isIntersecting;w!==x.v&&(x.v=w,w?E():(x.t=++gt,L(),B(8)))}),new ResizeObserver(st)];at.forEach(s=>s.observe(t)),D(()=>{b=o.map(s=>+s[2]()),S&&E()}),k(()=>{O=1,at.forEach(s=>s.disconnect()),T(2)})}var Et=dt('<button data-w-b="3" class="draft-cell" type="button"></button>');lt("Loom",(t,e)=>{let o=P(e.Cells),i=P(A(e.Pattern)),f=P(!1),n=t,c=k,r=matchMedia("(prefers-color-scheme: dark)"),a=()=>f.set(r.matches);a(),r.addEventListener("change",a),c(()=>r.removeEventListener("change",a));let u=p=>{let m=o().map(d=>({...d,Over:p(d.ID%4,d.ID>>2,d.Over)}));o.set(m),i.set(m.reduce((d,_)=>d|(_.Over?1<<_.ID:0),0))},b=p=>u((m,d,_)=>d*4+m===p?!_:_),l=F(t);wt(l.element(4),()=>o(),p=>A(p.ID),Et,(p,m)=>{let d=()=>m();X(p.element(3),"aria-pressed",()=>ut(d().Over),"attribute"),X(p.element(3),"aria-label",()=>ft(d().Name),"attribute"),C(p.element(3),"click",(()=>b(d().ID)))}),C(l.element(5),"click",(()=>u((p,m)=>(p+m)%2===0))),C(l.element(6),"click",(()=>u((p,m)=>(p+m)%4<2))),C(l.element(7),"click",(()=>u((p,m)=>((p>>1)+(m>>1))%2===0))),bt(l.element(1),`		uniform int pattern;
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
	`,[["pattern",1,()=>i()],["dark",1,()=>f()]],"loom.weft",50)});export{ft as a,ut as b,A as c,Mt as d,dt as e,F as f,Rt as g,X as h,C as i,It as j,wt as k};
