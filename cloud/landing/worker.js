export default {async fetch(r){
 const u=new URL(r.url),p=u.pathname;
 if(!Object.hasOwn(data,p)||!['GET','HEAD'].includes(r.method))return fetch(r);
 if(u.protocol==='http:')return Response.redirect('https://revlock.app'+p+u.search,301);
 const [b64,hash,id]=data[p];
 const headers={'Content-Type':'text/html; charset=utf-8','Cache-Control':'public, max-age=0, must-revalidate','ETag':'W/"'+id+'"','Strict-Transport-Security':'max-age=31536000','Content-Security-Policy':"default-src 'none'; connect-src 'self'; font-src 'self'; script-src 'self' 'sha256-"+hash+"'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; media-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'",'Cross-Origin-Opener-Policy':'same-origin','Permissions-Policy':'camera=(), microphone=(), geolocation=(), payment=(), usb=()','Referrer-Policy':'strict-origin-when-cross-origin','X-Content-Type-Options':'nosniff','X-Frame-Options':'DENY'};
 if(r.headers.get('If-None-Match')===headers.ETag)return new Response(null,{status:304,headers});
 return new Response(r.method==='HEAD'?null:new Response(Uint8Array.from(atob(b64),c=>c.charCodeAt(0))).body.pipeThrough(new DecompressionStream('gzip')),{headers})
}}