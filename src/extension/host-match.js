'use strict';
// One shared excluded-host matcher. Behaviour is the one the extension always had: a listed name matches that host and its
// subdomains (exact or ".name" suffix). Entries are already normalized by SailFileTypes.parseHosts when saved. A missing or
// non-array list excludes nothing. hosts is a single hostname or an array of hostnames; any match excludes.
(function(g){
// An entry with "*" is a pattern where "*" matches any number of characters (common download manager address-exception convention); like plain names it also covers
// subdomains. Plain entries are unchanged. Matching is linear and never backtracks: the pattern is split at "*" and each piece is
// searched in order, so no entry can make a decision slow. Limits are enforced here as well as when the list is saved, so an
// already stored entry cannot freeze anything: a pattern longer than 253 characters or with more than 8 stars, or with characters
// a hostname pattern cannot hold, matches nothing; a host longer than 253 characters is not matched by patterns.
const MAX_LEN=253,MAX_STARS=8;
function glob(parts,s){const first=parts[0],last=parts[parts.length-1];if(!s.startsWith(first)||!s.endsWith(last))return false;let pos=first.length;const end=s.length-last.length;if(end<pos)return false;
 for(let i=1;i<parts.length-1;i++){const k=s.indexOf(parts[i],pos);if(k<0||k+parts[i].length>end)return false;pos=k+parts[i].length}return true}
const cache=new Map();
function pattern(h){let r=cache.get(h);if(r===undefined){r=null;if(h.length<=MAX_LEN&&/^[a-z0-9.*-]+$/.test(h)){const parts=h.split('*');if(parts.length-1<=MAX_STARS)r=parts}if(cache.size>500)cache.clear();cache.set(h,r)}return r}
function patternMatches(parts,host){if(host.length>MAX_LEN)return false;if(glob(parts,host))return true;for(let i=host.indexOf('.');i>=0;i=host.indexOf('.',i+1))if(glob(parts,host.slice(i+1)))return true;return false}
function excluded(list,hosts){const l=(Array.isArray(list)?list:[]).filter(h=>typeof h!=='string'||!h.includes('/'));hosts=Array.isArray(hosts)?hosts.map(x=>typeof x==='string'?x.replace(/\.$/,''):x):typeof hosts==='string'?hosts.replace(/\.$/,''):hosts;const hs=Array.isArray(hosts)?hosts:[hosts];return l.some(h=>typeof h==='string'&&hs.some(host=>{if(typeof host!=='string')return false;if(!h.includes('*'))return host===h||host.endsWith('.'+h);const r=pattern(h);return !!r&&patternMatches(r,host)}))}
// excludedUrl(list, url): host entries as excluded(), plus "name/path" entries, which match a URL on that host (or a subdomain)
// whose path is that folder or inside it ("name/folder/" also matches "/folder" itself, as servers redirect to the folder).
// Fail closed: servers read an address more loosely than the browser, so before comparing, the path has unreserved %XX escapes
// decoded, backslashes read as slashes, repeated slashes collapsed and ";params" dropped from each folder name. An address on a
// host that has a path entry is excluded outright when its path holds an escaped slash, backslash, NUL or percent (%2F, %5C, %00, %25) or a
// folder made only of dots and spaces (".", "..", "..;", "...") left after decoding, because the folder it really reaches cannot be told. A trailing dot on the host is
// ignored and a blob: address uses the host inside it. Folder names stay case-sensitive. A URL that cannot be parsed is not
// excluded by a path entry.
const UNRES=/[A-Za-z0-9._~-]/;
function unescapeUnreserved(s){return s.replace(/%([0-9A-Fa-f]{2})/g,(m,x)=>{const c=String.fromCharCode(parseInt(x,16));return UNRES.test(c)?c:'%'+x.toUpperCase()})}
function segsOf(p){return unescapeUnreserved(p.replace(/\\/g,'/')).split('/').map(s=>{const k=s.indexOf(';');return k<0?s:s.slice(0,k)})}
// Windows-style servers ignore trailing dots and spaces in a folder name, so they are dropped before comparing.
function cleanPath(p){const segs=segsOf(p).map(s=>s.replace(/(?:\.| |%20)+$/,''));return segs.filter((s,n)=>s!==''||n===segs.length-1).join('/').replace(/^(?!\/)/,'/')}
// A folder made only of dots and spaces (".", "..", "..;", "...", ". ") may be read as a dot segment, so the real folder is unknown.
function risky(p){return /%(2f|5c|00|25)/i.test(p)||segsOf(p).some(s=>s!==''&&/^(?:\.| |%20)+$/.test(s))}
function excludedUrl(list,url){let u;try{u=new URL(String(url))}catch{return false}
 if(u.protocol==='blob:'){try{u=new URL(u.pathname)}catch{return false}}
 const host=u.hostname.toLowerCase().replace(/\.$/,'');
 if(excluded(list,host))return true;const l=Array.isArray(list)?list:[];
 const entries=l.filter(e=>typeof e==='string'&&e.includes('/')&&excluded([e.slice(0,e.indexOf('/'))],host));
 if(!entries.length)return false;
 if(risky(u.pathname))return true;
 const p=cleanPath(u.pathname);
 return entries.some(e=>{let path=cleanPath(e.slice(e.indexOf('/')));if(path.length>1&&path.endsWith('/'))path=path.slice(0,-1);return p===path||p.startsWith(path+'/')})}
g.SailHostLimits={MAX_LEN,MAX_STARS};
g.SailHostMatch={excluded,excludedUrl};
})(globalThis);
