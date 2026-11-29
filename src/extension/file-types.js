// Shared pure takeover policy. Missing/disabled policy preserves existing behavior.
(function(g){'use strict';
const standard='zip 7z rar tar gz xz bz2 exe msi pdf iso mp4 mkv mp3 wav flac epub csv doc docx xls xlsx ppt pptx';
function parse(value){const parts=String(value||'').trim().toLowerCase().split(/[\s,;]+/).filter(Boolean).map(x=>x.replace(/^\*?\./,''));if(parts.length>100||parts.some(x=>!/^[a-z0-9][a-z0-9_-]{0,15}$/.test(x)))throw Error('Use up to 100 file extensions, separated by spaces.');return [...new Set(parts)]}
function allowed(cfg,url,name,size){const min=Number(cfg.captureMinKB);if(min>0&&size>0&&size<min*1024)return false;if(!cfg.fileTypeFilterEnabled)return true;let types;try{types=parse(cfg.captureFileTypes)}catch{return false}let filename=name||'';if(!filename){try{filename=decodeURIComponent(new URL(url).pathname.split('/').pop())}catch{return false}}const extension=filename.toLowerCase().split('.');return extension.length>1&&types.includes(extension.pop())}
// Excluded-host entries: a leading "*." is accepted and means the same as the bare domain (the domain and its subdomains). A bare "*", "*." or a wildcard on a single label (like *.com) is refused, not dropped.
function parseHostNames(value){const bad=()=>Error('Use hostnames or hostname/path, maximum 100.');const hosts=String(value||'').split(/\s+/).map(s=>s.trim().toLowerCase()).filter(Boolean).map(s=>{
 // Some download managers document "*" as matching any number of characters.
 // "*.name.tld" keeps its older stored meaning (name.tld and its subdomains). Any other pattern with "*" is kept as a pattern, but must
 // have at least two labels and one whole label without "*" that is not the last label, so "*", "*.com", "*.*.com" and "a*.com" are refused.
 if(!s.includes('*'))return s;let r=s.replace(/^\*\./,'');if(r!==s&&!r.includes('*')){if(!r.includes('.'))throw bad();return r}
 if(!/^[a-z0-9.*-]+$/.test(s)||s.length>253||s.split('*').length-1>8)throw bad();const labels=s.split('.');if(labels.length<2||labels.some(l=>l===''))throw bad();if(!labels.slice(0,-1).some(l=>l&&!l.includes('*')))throw bad();return s});
 if(hosts.length>100||hosts.some(h=>h.includes('*')?!/^[a-z0-9.*-]+$/.test(h):!/^([a-z0-9-]+\.)*[a-z0-9-]+$/.test(h)))throw bad();return [...new Set(hosts)]}
// An entry "name/path" excludes only addresses on that host (or its subdomains) whose path is that folder or inside it. The path is
// case-sensitive, has no query, fragment, "*" or ".." parts, and is at most 200 characters; "name/" is the same as "name".
function parseHosts(value){const bad=()=>Error('Use hostnames or hostname/path, maximum 100.');const out=[];const names=[];
 for(const raw of String(value||'').split(/\s+/).map(x=>x.trim()).filter(Boolean)){const k=raw.indexOf('/');if(k<0){names.push(raw);continue}
  const host=parseHostNames(raw.slice(0,k));let path=raw.slice(k);if(host.length!==1)throw bad();
  if(path.length>200||!/^\/[A-Za-z0-9._~!$&'()+,;=:@%\/-]*$/.test(path)||/%(?![0-9A-Fa-f]{2})/.test(path)||/%(2e|2f|5c|00)/i.test(path)||path.split('/').some(seg=>seg==='..'||seg==='.')||path.includes('//'))throw bad();
  out.push(path==='/'?host[0]:host[0]+path)}
 const all=[...parseHostNames(names.join(' ')),...out];if(all.length>100)throw bad();return [...new Set(all)]}
const menuIds=['link','links','video'];const menuBoxes={menuLink:'link',menuLinks:'links',menuVideo:'video'};
const keyIds=['ctrl','shift','alt','meta'];const keyBoxes={keyCtrl:'ctrl',keyShift:'shift',keyAlt:'alt',keyMeta:'meta'};
// Keys that, held during a link click, skip Sail capture. Missing setting = all four (the original behaviour).
function skipKeys(cfg){return Array.isArray(cfg&&cfg.preventKeys)?keyIds.filter(k=>cfg.preventKeys.includes(k)):keyIds}
function keyHeld(cfg,e){const k=skipKeys(cfg);return k.includes('ctrl')&&e.ctrlKey||k.includes('shift')&&e.shiftKey||k.includes('alt')&&e.altKey||k.includes('meta')&&e.metaKey}
g.SailFileTypes={parse,allowed,standard,parseHosts,menuIds,menuBoxes,keyIds,keyBoxes,skipKeys,keyHeld};
})(globalThis);
