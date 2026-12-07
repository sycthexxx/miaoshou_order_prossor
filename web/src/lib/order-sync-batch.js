export const syncAccountIds=accounts=>[...new Set(accounts.map(account=>account.id))];

export async function startAccountSync(api,id,kind,initialRead){
 const path='/accounts/'+encodeURIComponent(id);
 const read=()=>api(path+'/status');
 const status=await (initialRead??read());
 if(status.sync?.state==='running')return status;
 try{return await api(path+'/'+kind,{method:'POST'})}
 catch(error){
  if(error.status===409){
   const latest=await read().catch(()=>null);
   if(latest?.sync?.state==='running')return latest;
  }
  throw error;
 }
}

export function syncStateLabel(job){
 if(job.state==='completed'&&job.scope!=='products'){
  if(job.importState==='pending')return '采集完成，待入库';
  if(job.importState==='unknown')return '采集完成，入库状态待确认';
  if(job.importState==='imported')return '订单列表已入库';
  if(job.importState==='partial')return '订单页已入库，待处理范围待核对';
 }
 return {running:'采集中',completed:'采集完成',failed:'失败',cancelled:'已停止'}[job.state]||job.state;
}

// One status read per account. Changing the permission scope or starting a
// mutation invalidates earlier reads, including ones still in flight.
export function createAccountStatusFeed(api,{update,failed,remove}){
 const entries=new Map();
 function read(id,entry){
  if(entry.pending)return;
  const suffix=entry.management?'?management=1':'';
  const request=api('/accounts/'+encodeURIComponent(id)+'/status'+suffix);
  entry.pending=request;
  const current=()=>entries.get(id)===entry&&entry.pending===request;
  request.then(state=>{if(current())update(id,state)},error=>{if(current())failed(id,error)})
   .finally(()=>{if(current())entry.pending=null});
 }
 function setTargets(ids,management=false){
  const targets=new Set(ids);
  for(const [id,entry] of entries){
   if(targets.has(id)&&entry.management===management)continue;
   entries.delete(id);
   remove(id);
  }
  for(const id of targets){
   if(entries.has(id))continue;
   const entry={management,pending:null};
   entries.set(id,entry);
   read(id,entry);
  }
 }
 async function mutate(id,operation){
  const entry=entries.get(id);
  if(!entry)throw new Error('当前账号不可用');
  if(entry.mutating)throw new Error('当前账号操作进行中');
  const previous=entry.pending;
  const current=()=>entries.get(id)===entry;
  const guardedApi=(...args)=>{
   if(!current())throw new Error('当前账号权限或页面已变更');
   return api(...args);
  };
  const request=Promise.resolve().then(()=>operation(guardedApi,previous));
  entry.mutating=true;
  entry.pending=request;
  try{
   const state=await request;
   if(current())update(id,state);
   return state;
  }finally{entry.pending=null;entry.mutating=false}
 }
 return {setTargets,poll(){for(const [id,entry] of entries)read(id,entry)},mutate};
}
