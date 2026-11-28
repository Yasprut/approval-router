// Only /versions/{id} graph payloads are immutable. Freshness, reports and
// active pointers always go to the server when explicitly requested.
export function createReadCache(read,limit=16){
 const snapshots=new Map(),pending=new Map();let generation=0;
 const cached=async function(path,options={}){
  if((options.method||'GET')!=='GET'||options.signal)return read(path,options);
  const immutable=/^\/admin\/versions\/[^/]+$/.test(path);
  if(immutable&&snapshots.has(path))return snapshots.get(path);
  if(pending.has(path))return pending.get(path);
  const epoch=generation;const request=Promise.resolve().then(()=>read(path,options));pending.set(path,request);
  try{const data=await request;if(immutable&&epoch===generation){snapshots.set(path,data);if(snapshots.size>limit)snapshots.delete(snapshots.keys().next().value);}return data;}
  finally{if(pending.get(path)===request)pending.delete(path);}
 };
 cached.clear=()=>{generation++;snapshots.clear();pending.clear()};return cached;
}
