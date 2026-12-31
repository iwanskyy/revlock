(()=>{
const $=(q,o=document)=>o.querySelector(q),all=(q,o=document)=>[...o.querySelectorAll(q)],still=matchMedia('(prefers-reduced-motion: reduce)');
document.documentElement.classList.add('js');

// Things arrive once, when they come into view.
const io=new IntersectionObserver(l=>l.forEach(e=>{if(e.isIntersecting){e.target.classList.add('here');io.unobserve(e.target)}}),{rootMargin:'0px 0px -8% 0px'});
all('.rise').forEach(e=>io.observe(e));

const head=$('header'),stuck=()=>head.classList.toggle('stuck',scrollY>8);
addEventListener('scroll',stuck,{passive:true});stuck();
const menu=$('.menu');
menu.addEventListener('click',e=>{if(e.target.closest('a'))menu.open=false});
document.addEventListener('click',e=>{if(!menu.contains(e.target))menu.open=false});
document.addEventListener('keydown',e=>{if(e.key==='Escape'&&menu.open){menu.open=false;$('summary',menu).focus()}});

const cells=$('.cells');
let queue=0,point;
cells.addEventListener('pointermove',e=>{
 if(e.pointerType!=='mouse'||still.matches)return;
 point=e.target.closest('.cell');if(!point||queue)return;
 queue=requestAnimationFrame(()=>{
  queue=0;if(!point)return;
  const r=point.getBoundingClientRect();
  point.style.setProperty('--mx',e.clientX-r.left+'px');
  point.style.setProperty('--my',e.clientY-r.top+'px')
 })
},{passive:true});
const watcher=new IntersectionObserver(items=>items.forEach(({target,isIntersecting})=>{
 target.classList.toggle('view',isIntersecting);
 if(isIntersecting)target.classList.add('seen')
}),{rootMargin:'0px 0px -3% 0px'});
all('.cell,.facts>div,.pair,.lanes,.path,.qa').forEach(el=>watcher.observe(el));
// A frame with steps. The first one plays by itself until somebody takes over.
for(const film of all('.film')){
 const tabs=all('.steps button',film),shots=all('.shot',film),halt=$('.halt',film);
 let at=0;
 const show=n=>{film.style.setProperty('--dir',n>at?1:-1);at=n;tabs.forEach((b,i)=>b.setAttribute('aria-pressed',i===n));shots.forEach((s,i)=>s.classList.toggle('on',i===n))};
 const stop=()=>{film.classList.remove('plays');if(halt)halt.hidden=true};
 tabs.forEach((b,i)=>b.onclick=()=>{stop();show(i)});
 if(!halt||still.matches)continue;
 film.classList.add('plays','rest');halt.hidden=false;halt.onclick=stop;
 $('.steps',film).addEventListener('animationend',e=>{if(e.animationName==='fill'&&film.classList.contains('plays'))show((at+1)%tabs.length)});
 let seen=false,over=false;const set=()=>film.classList.toggle('rest',!seen||over);
 new IntersectionObserver(l=>{seen=l.at(-1).isIntersecting;set()},{threshold:.35}).observe(film);
 $('.reel',film).addEventListener('pointerenter',e=>{over=e.pointerType==='mouse';set()});
 $('.reel',film).addEventListener('pointerleave',()=>{over=false;set()});
 $('.reel',film).addEventListener('focusin',stop);
}
const swap=$('.swap');$('input',swap).oninput=e=>swap.style.setProperty('--x',e.target.value+'%');

// The folded ribbon: the mark of Revlock, drawn many times along a path.
requestAnimationFrame(()=>requestAnimationFrame(()=>{
const canvas=$('.fold'),hero=$('.open');
const diagnostics=location.hash==='#fps';
let panel;
if(diagnostics){
 panel=document.createElement('output');
 panel.style.cssText='position:fixed;bottom:14px;left:14px;z-index:90;pointer-events:none;background:#0b1117ed;border:1px solid #ffffff35;border-radius:8px;color:#f1f3f2;font:12px monospace;padding:10px 12px';
 panel.textContent='Revlock · …';
 document.body.append(panel)
}
function report(data){
 if(panel)panel.textContent=data.mode+' · '+data.fps+' fps · '+data.ms+' ms'
}
function renderer(c,log,plain=false){
 function makeGPU(){
 if(typeof document!=='undefined'||!c.getContext)return null;
 const gl=c.getContext('webgl2',{alpha:true,antialias:true,depth:false,stencil:false,failIfMajorPerformanceCaveat:true});
 if(!gl)return null;
 const info=gl.getExtension('WEBGL_debug_renderer_info');
 if(info&&/swiftshader|llvmpipe|software rasterizer/i.test(gl.getParameter(info.UNMASKED_RENDERER_WEBGL)))throw Error('Software rendering');
 const program=gl.createProgram();
 function compile(type,src){
  const shader=gl.createShader(type);
  gl.shaderSource(shader,src);gl.compileShader(shader);
  if(!gl.getShaderParameter(shader,gl.COMPILE_STATUS))throw Error(gl.getShaderInfoLog(shader));
  gl.attachShader(program,shader)
 }
 compile(gl.VERTEX_SHADER,`#version 300 es
 layout(location=0) in vec2 point;
 layout(location=1) in vec3 edge;
 uniform vec3 motion;
 out vec4 color;
 void main(){
  float u=float(gl_InstanceID)/33.,z=2.*u-1.,t=motion.x;
  float wave=sin(t-3.1*u),twist=sin(3.14159265*u),warm=.5+.5*cos(6.*u-1.6*t);
  float a=.14*sin(t*.71)+.33*wave+.14*motion.y;
  vec2 center=vec2(88.+z*(24.+5.*cos(t)+6.*motion.y)+twist*5.*sin(t),
                   87.-z*(13.+5.*sin(t*.8)+6.*motion.z)+twist*10.*wave);
  mat2 deform=mat2(.91+.17*cos(t+u*3.)+.08*twist,.06*wave,.15*wave,1.+.12*sin(2.*t-3.*u));
  vec2 p=point+edge.xy*(.31+.24*warm);
  vec2 pos=center+mat2(cos(a),sin(a),-sin(a),cos(a))*deform*(p-vec2(49.,50.));
  gl_Position=vec4((pos/88.-1.)*vec2(1.,-1.),0.,1.);
  color=vec4(vec3(11.,17.,23.)/255.,.498);
  if(edge.z>0.){
   float b=.47+.21*sin(4.*u-t),x=dot(point-vec2(10.,13.),vec2(75.,78.))/11709.;
   vec3 ice=vec3(147.,180.,199.),ink=vec3(18.,27.,35.),gold=vec3(222.,148.,99.),paper=vec3(241.,243.,242.);
   vec3 rgb=mix(ice,ink,smoothstep(0.,b*.6,x));
   rgb=mix(rgb,gold,smoothstep(b*.6,b,x));
   rgb=mix(rgb,paper,smoothstep(b,b+.1,x));
   rgb=mix(rgb,ice,smoothstep(b+.1,b+.22,x));
   color=vec4(mix(rgb,ink,smoothstep(b+.22,1.,x))/255.,.72+.27*warm);
  }
 }`);
 compile(gl.FRAGMENT_SHADER,`#version 300 es
 precision mediump float;
 in vec4 color;
 out vec4 pixel;
 void main(){pixel=color;}`);
 gl.linkProgram(program);
 if(!gl.getProgramParameter(program,gl.LINK_STATUS))throw Error(gl.getProgramInfoLog(program));
 gl.useProgram(program);
 const [face,indices,outline]=[[[46,10],[47.999,10.104],[49.991,10.412],[51.969,10.922],[53.926,11.63],[55.855,12.532],[57.75,13.625],[59.603,14.906],[61.407,16.37],[63.156,18.016],[64.843,19.838],[66.459,21.834],[68.0,24.0],[84,48],[86.17,51.823],[87.694,55.75],[88.594,59.719],[88.889,63.667],[88.601,67.531],[87.75,71.25],[86.358,74.76],[84.444,78.0],[82.031,80.906],[79.139,83.417],[75.788,85.469],[72.0,87.0],[70.751,87.459],[69.505,87.843],[68.266,88.156],[67.037,88.407],[65.822,88.603],[64.625,88.75],[63.448,88.855],[62.296,88.926],[61.172,88.969],[60.079,88.991],[59.02,88.999],[58.0,89.0],[32,89.0],[28.817,88.796],[25.782,88.199],[22.922,87.234],[20.259,85.926],[17.819,84.298],[15.625,82.375],[13.702,80.181],[12.074,77.741],[10.766,75.078],[9.801,72.218],[9.204,69.183],[9.0,66.0],[9.144,63.335],[9.569,60.847],[10.266,58.547],[11.222,56.444],[12.429,54.55],[13.875,52.875],[15.55,51.429],[17.444,50.222],[19.547,49.266],[21.847,48.569],[24.335,48.144],[27.0,48.0],[29.572,48.237],[31.824,48.894],[33.812,49.891],[35.593,51.148],[37.22,52.586],[38.75,54.125],[40.238,55.685],[41.741,57.185],[43.312,58.547],[45.009,59.69],[46.887,60.534],[49.0,61.0],[51.182,61.298],[53.208,61.218],[55.047,60.797],[56.667,60.074],[58.036,59.087],[59.125,57.875],[59.901,56.475],[60.333,54.926],[60.391,53.266],[60.042,51.532],[59.255,49.764],[58.0,48.0],[35,29],[33.058,26.946],[31.718,24.815],[30.953,22.656],[30.741,20.519],[31.056,18.45],[31.875,16.5],[33.173,14.716],[34.926,13.148],[37.109,11.844],[39.699,10.852],[42.671,10.221]],[98,0,1,98,1,2,98,2,3,98,3,4,98,4,5,98,5,6,98,6,7,98,7,8,98,8,9,98,9,10,98,10,11,98,11,12,98,12,13,98,13,14,98,14,15,98,15,16,98,16,17,98,17,18,98,18,19,98,19,20,98,20,21,98,21,22,98,22,23,98,23,24,24,25,26,24,26,27,24,27,28,24,28,29,24,29,30,24,30,31,24,31,32,24,32,33,24,33,34,24,34,35,24,35,36,24,36,37,24,37,38,24,38,39,24,39,40,24,40,41,24,41,42,24,42,43,24,43,44,24,44,45,24,45,46,24,46,47,24,47,48,24,48,49,24,49,50,24,50,51,24,51,52,24,52,53,24,53,54,24,54,55,24,55,56,24,56,57,24,57,58,24,58,59,24,59,60,24,60,61,24,61,62,24,62,63,63,64,65,63,65,66,63,66,67,63,67,68,63,68,69,63,69,70,63,70,71,24,63,71,24,71,72,24,72,73,24,73,74,24,74,75,24,75,76,24,76,77,24,77,78,24,78,79,24,79,80,24,80,81,24,81,82,24,82,83,24,83,84,98,24,84,98,84,85,98,85,86,98,86,87,98,87,88,98,88,89,98,89,90,98,90,91,98,91,92,98,92,93,98,93,94,98,94,95,98,95,96,98,96,97],[[46.0,10.0],[47.999,10.104],[49.991,10.412],[51.969,10.922],[53.926,11.63],[55.855,12.532],[57.75,13.625],[59.603,14.906],[61.407,16.37],[63.156,18.016],[64.843,19.838],[66.459,21.834],[68.0,24.0],[70.0,27.0],[72.0,30.0],[74.0,33.0],[76.0,36.0],[78.0,39.0],[80.0,42.0],[82.0,45.0],[84.0,48.0],[86.17,51.823],[87.694,55.75],[88.594,59.719],[88.889,63.667],[88.601,67.531],[87.75,71.25],[86.358,74.76],[84.444,78.0],[82.031,80.906],[79.139,83.417],[75.788,85.469],[72.0,87.0],[70.751,87.459],[69.505,87.843],[68.266,88.156],[67.037,88.407],[65.822,88.603],[64.625,88.75],[63.448,88.855],[62.296,88.926],[61.172,88.969],[60.079,88.991],[59.02,88.999],[58.0,89.0],[54.75,89.0],[51.5,89.0],[48.25,89.0],[45.0,89.0],[41.75,89.0],[38.5,89.0],[35.25,89.0],[32.0,89.0],[28.817,88.796],[25.782,88.199],[22.922,87.234],[20.259,85.926],[17.819,84.298],[15.625,82.375],[13.702,80.181],[12.074,77.741],[10.766,75.078],[9.801,72.218],[9.204,69.183],[9.0,66.0],[9.144,63.335],[9.569,60.847],[10.266,58.547],[11.222,56.444],[12.429,54.55],[13.875,52.875],[15.55,51.429],[17.444,50.222],[19.547,49.266],[21.847,48.569],[24.335,48.144],[27.0,48.0],[29.572,48.237],[31.824,48.894],[33.812,49.891],[35.593,51.148],[37.22,52.586],[38.75,54.125],[40.238,55.685],[41.741,57.185],[43.312,58.547],[45.009,59.69],[46.887,60.534],[49.0,61.0],[51.182,61.298],[53.208,61.218],[55.047,60.797],[56.667,60.074],[58.036,59.087],[59.125,57.875],[59.901,56.475],[60.333,54.926],[60.391,53.266],[60.042,51.532],[59.255,49.764],[58.0,48.0],[54.714,45.286],[51.429,42.571],[48.143,39.857],[44.857,37.143],[41.571,34.429],[38.286,31.714],[35.0,29.0],[33.058,26.946],[31.718,24.815],[30.953,22.656],[30.741,20.519],[31.056,18.45],[31.875,16.5],[33.173,14.716],[34.926,13.148],[37.109,11.844],[39.699,10.852],[42.671,10.221]]];
 const points=[],n=outline.length;
 for(const p of face)points.push(...p,0,0,0);
 for(let i=0;i<n;i++){
  const p=outline[i],a=outline[(i+n-1)%n],b=outline[(i+1)%n];
  const normal=([x,y],[X,Y])=>{const len=Math.hypot(X-x,Y-y);return [(Y-y)/len,(x-X)/len]};
  const [x,y]=normal(a,p),[X,Y]=normal(p,b),scale=1/Math.max(.5,1+x*X+y*Y);
  for(const s of [-scale,scale])points.push(...p,(x+X)*s,(y+Y)*s,1);
  const j=face.length+2*i,k=face.length+2*((i+1)%n);
  indices.push(j,j+1,k,k,j+1,k+1)
 }
 function buffer(target,arr){
  gl.bindBuffer(target,gl.createBuffer());gl.bufferData(target,arr,gl.STATIC_DRAW)
 }
 buffer(gl.ARRAY_BUFFER,new Float32Array(points));
 buffer(gl.ELEMENT_ARRAY_BUFFER,new Uint16Array(indices));
 gl.enableVertexAttribArray(0);gl.vertexAttribPointer(0,2,gl.FLOAT,false,20,0);
 gl.enableVertexAttribArray(1);gl.vertexAttribPointer(1,3,gl.FLOAT,false,20,8);
 gl.enable(gl.BLEND);gl.blendFuncSeparate(gl.SRC_ALPHA,gl.ONE_MINUS_SRC_ALPHA,gl.ONE,gl.ONE_MINUS_SRC_ALPHA);
 const loc=gl.getUniformLocation(program,'motion');
 c.addEventListener('webglcontextlost',()=>self.postMessage('fallback'));
 return ()=>{
  gl.viewport(0,0,c.width,c.height);gl.clear(gl.COLOR_BUFFER_BIT);
  gl.uniform3f(loc,time*.46,px,py);
  gl.drawElementsInstanced(gl.TRIANGLES,indices.length,gl.UNSIGNED_SHORT,0,34)
 }
}

 const gpu=plain?null:makeGPU(),g=gpu?null:c.getContext('2d'),{sin,cos,PI}=Math;
 const mark=new Path2D('M46 10C54 10 62 15 68 24L84 48C94 63 88 82 72 87C67 89 62 89 58 89H32C19 89 9 79 9 66C9 55 16 48 27 48C38 48 40 60 49 61C58 63 64 55 58 48L35 29C26 21 32 10 46 10Z');
let time=0,last=null,seen=true,ask,px=0,py=0,ax=0,ay=0;
function paint(){
 const t=time*.46,N=level<.55?18:level<.75?25:34,k=c.width/176;
 g.setTransform(k,0,0,k,0,0);g.clearRect(0,0,176,176);
 for(let i=0;i<N;i++){
  const u=i/(N-1),z=2*u-1,wave=sin(t-3.1*u),twist=sin(PI*u);
  g.save();
  g.translate(88+z*(24+5*cos(t)+6*px)+twist*5*sin(t),87-z*(13+5*sin(t*.8)+6*py)+twist*10*wave);
  g.rotate(.14*sin(t*.71)+.33*wave+.14*px);
  g.transform(.91+.17*cos(t+u*3)+.08*twist,.06*wave,.15*wave,1+.12*sin(2*t-3*u),0,0);
  g.translate(-49,-50);
  const warm=.5+.5*cos(6*u-1.6*t),lamp=g.createLinearGradient(10,13,85,91),band=.47+.21*sin(4*u-t);
  lamp.addColorStop(0,'#93B4C7');lamp.addColorStop(band*.6,'#121b23');lamp.addColorStop(band,'#DE9463');lamp.addColorStop(band+.1,'#F1F3F2');lamp.addColorStop(band+.22,'#93B4C7');lamp.addColorStop(1,'#121b23');
  g.fillStyle='#0b1117';g.globalAlpha=1-Math.pow(.66,57/N);g.fill(mark);
  g.lineWidth=(.48+warm*.39)*Math.sqrt(57/N);g.globalAlpha=.72+.27*warm;g.strokeStyle=lamp;g.stroke(mark);
  g.restore();
 }
}

 let side=0,running=false,handle=0,previous=0,level=1,slow=0,count=0,vx=0,vy=0;
 let overload=0,debug=false,since=0,ticks=0;
 let budget=1000/60,good=0;
 function draw(){
  const n=Math.round(side*level);
  if(c.width!==n)c.width=c.height=n;
  if(gpu)gpu();else paint()
 }
 function loop(now){
  const dt=previous?Math.min(50,now-previous):budget;
  previous=now;
  const d=dt*.001;
  time+=d;
  // Critically damped response: retain velocity across pointer changes.
  const decay=Math.exp(-9*d);
  const x=px-ax,y=py-ay,dx=vx+9*x,dy=vy+9*y;
  px=ax+(x+d*dx)*decay;py=ay+(y+d*dy)*decay;
  vx=(vx-9*d*dx)*decay;vy=(vy-9*d*dy)*decay;
  if(dt>=5&&dt<budget*.88)budget=dt;
  if(gpu){
   overload=dt>35?overload+1:Math.max(0,overload-1);
   if(overload>=8){running=false;self.postMessage('fallback');return}
  }
  if(dt>budget*1.26)slow++;
  if(++count===24){
   if(slow>=4){
    level=Math.max(!gpu&&budget<11?.49:.6,level*.84);good=0
   }else if(!slow&&++good>=20){
    level=Math.min(1,level/.84);good=0
   }else if(slow)good=0;
   slow=count=0
  }
  draw();
  if(debug){
   if(!since)since=now;
   else if(++ticks&&now-since>=1000){
    const ms=(now-since)/ticks;
    log({mode:gpu?'WebGL 2':'Canvas 2D',fps:Number((1000/ms).toFixed(1)),ms:ms.toFixed(2)});
    ticks=0;since=now
   }
  }
  handle=requestAnimationFrame(loop)
 }
 return state=>{
  debug=state.debug;
  if(state.interval)budget=Math.min(state.interval,budget);
  ax=state.x;ay=state.y;
  if(side!==state.side){side=state.side;draw()}
  if(running===state.run)return;
  running=state.run;
  if(running){previous=0;ticks=since=0;handle=requestAnimationFrame(loop)}
  else cancelAnimationFrame(handle)
 }
}
function background(){
 let receive;
 self.onmessage=({data})=>{
  if(data.surface){
   if(!self.requestAnimationFrame)throw Error('Missing worker frame clock');
   try{receive=renderer(data.surface,d=>self.postMessage(d),data.plain)}
   catch{receive=null;self.postMessage(data.plain?'local':'fallback');return}
  }
  receive?.(data)
 }
}
let target=canvas,worker,send,url,queued=0,visible=true;
const state={debug:diagnostics,x:0,y:0,run:false,side:0};
function startLocal(){
 if(worker){worker.terminate();worker=null}
 if(url)URL.revokeObjectURL(url);
 const copy=target.cloneNode(false);
 target.replaceWith(copy);resize.disconnect();visibility.disconnect();
 target=copy;send=renderer(target,report);
 resize.observe(target);visibility.observe(target);refresh()
}
function refresh(){
 state.side=Math.max(1,Math.min(760,Math.round(target.clientWidth*Math.min(devicePixelRatio,1.42))));
 if(panel&&(!visible||document.hidden||still.matches||navigator.connection?.saveData))panel.textContent="Revlock · paused";
 state.run=visible&&!document.hidden&&!still.matches&&!navigator.connection?.saveData;
 send(state)
}
const resize=new ResizeObserver(refresh);
const visibility=new IntersectionObserver(items=>{visible=items.at(-1).isIntersecting;refresh()});
if(canvas.transferControlToOffscreen&&window.Worker&&!still.matches&&!navigator.connection?.saveData){
 try{
  url=URL.createObjectURL(new Blob([renderer.toString(),'\n(',background.toString(),')()'],{type:'text/javascript'}));
  worker=new Worker(url);
  const surface=canvas.transferControlToOffscreen();
  let plain=false;
  worker.onmessage=e=>{
   if(e.data==='local')return startLocal();
   if(e.data!=='fallback')return report(e.data);
   if(plain)return;
   plain=true;
   const copy=target.cloneNode(false);
   target.replaceWith(copy);resize.disconnect();visibility.disconnect();
   target=copy;
   const fresh=target.transferControlToOffscreen();
   worker.postMessage({...state,surface:fresh,plain:true},[fresh]);
   resize.observe(target);visibility.observe(target)
  };
  worker.onerror=e=>{e.preventDefault();startLocal()};
  worker.postMessage({surface,side:Math.min(760,Math.round(canvas.clientWidth*Math.min(devicePixelRatio,1.42))),x:0,y:0,run:false},[surface]);
  send=data=>worker.postMessage(data);
  URL.revokeObjectURL(url)
 }catch{startLocal()}
}else send=renderer(target,report);
resize.observe(target);visibility.observe(target);refresh();
// Observe the page clock separately when the rendering thread misses a refresh.
let sample=0;
function calibrate(){
 cancelAnimationFrame(sample);
 if(!state.run)return;
 let last=0,intervals=[];
 function probe(now){
  if(!state.run)return;
  if(last&&now-last>=5)intervals.push(now-last);
  last=now;
  if(intervals.length<18){sample=requestAnimationFrame(probe);return}
  state.interval=Math.min(1000/60,intervals.sort((a,b)=>a-b)[2]);
  send(state)
 }
 sample=requestAnimationFrame(probe)
}
calibrate();
window.addEventListener('resize',calibrate,{passive:true});
document.addEventListener('visibilitychange',calibrate);
function aim(x,y){
 if(!state.run)return;
 state.x=x;state.y=y;
 if(!queued)queued=requestAnimationFrame(()=>{queued=0;send(state)})
}
hero.addEventListener('pointermove',e=>{if(e.pointerType==='mouse')aim(2*e.clientX/innerWidth-1,2*e.clientY/innerHeight-1)},{passive:true});
hero.addEventListener('pointerleave',()=>aim(0,0));
still.addEventListener('change',refresh);
document.addEventListener('visibilitychange',refresh);
}));
})();
