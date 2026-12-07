import assert from 'node:assert/strict';
import {test} from 'node:test';
import {createAccountStatusFeed,startAccountSync,syncAccountIds,syncStateLabel} from '../../web/src/lib/order-sync-batch.js';

test('deduplicates accessible accounts and reuses a running task',async()=>{
 assert.deepEqual(syncAccountIds([{id:'2'},{id:'1'},{id:'2'}]),['2','1']);
 const active={sync:{state:'running',scope:'all',page:2}};
 const result=await startAccountSync(async path=>{
  assert.equal(path,'/accounts/2/status');
  return active;
 },'2','sync-pending');
 assert.equal(result,active);
});

test('adopts progress if a different user starts syncing before the POST',async()=>{
 const calls=[];
 const active={sync:{state:'running',scope:'products'}};
 const result=await startAccountSync(async (path,options)=>{
  calls.push([path,options?.method]);
  if(calls.length===1)return {sync:null};
  if(calls.length===2)throw Object.assign(new Error('已有任务'),{status:409});
  return active;
 },'1','sync');
 assert.equal(result,active);
 assert.deepEqual(calls,[['/accounts/1/status',undefined],['/accounts/1/sync','POST'],['/accounts/1/status',undefined]]);
});

test('passes retryable failures through without sending a second start request',async()=>{
 const error=Object.assign(new Error('请先登录妙手'),{status:409});
 let posts=0;
 await assert.rejects(()=>startAccountSync(async (_path,options)=>{
  if(options?.method==='POST'){posts++;throw error}
  return {sync:null};
 },'2','sync-pending'),error);
 assert.equal(posts,1);
});

test('account status is shared across polls, including the status check when starting a sync',async()=>{
 const updates=[],calls=[],resolve=[];
 const api=(path,options)=>{
  calls.push([path,options?.method]);
  return new Promise(done=>resolve.push(done));
 };
 const feed=createAccountStatusFeed(api,{update:(id,state)=>updates.push([id,state]),failed:assert.fail,remove(){}});
 feed.setTargets(['1','1']);
 feed.poll();
 const action=feed.mutate('1',(request,read)=>startAccountSync(request,'1','sync',read));
 feed.poll();
 assert.equal(calls.length,1);
 resolve.shift()({sync:null});
 await new Promise(done=>setImmediate(done));
 assert.deepEqual(calls,[['/accounts/1/status',undefined],['/accounts/1/sync','POST']]);
 assert.deepEqual(updates,[]);
 const state={sync:{scope:'all',state:'running'}};
 resolve.shift()(state);
 await action;
 assert.deepEqual(updates,[['1',state]]);
});

test('outdated status reads cannot replace stop results or publish after switching accounts or permission scope',async()=>{
 const requests=[],updates=[],removed=[];
 const api=(path,options)=>new Promise((resolve,reject)=>requests.push({path,options,resolve,reject}));
 const feed=createAccountStatusFeed(api,{update:(id,state)=>updates.push([id,state]),failed:assert.fail,remove:id=>removed.push(id)});
 feed.setTargets(['1']);
 const stop=feed.mutate('1',request=>request('/accounts/1/stop-sync',{method:'POST'}));
 await Promise.resolve();
 requests[1].resolve({sync:{state:'cancelled'}});
 await stop;
 requests[0].resolve({sync:{state:'running'}});
 feed.poll();
 feed.setTargets(['1','2'],true);
 assert.deepEqual(requests.slice(2).map(r=>r.path),['/accounts/1/status','/accounts/1/status?management=1','/accounts/2/status?management=1']);
 requests[2].reject(new Error('stale scope'));
 feed.setTargets([]);
 requests[3].resolve({private:'old management response'});
 requests[4].reject(new Error('page closed'));
 await new Promise(done=>setImmediate(done));
 assert.deepEqual(updates,[['1',{sync:{state:'cancelled'}}]]);
 assert.deepEqual(removed,['1','1','2']);
});

test('a transient status failure is retried, and removed accounts cannot start after a slow initial read',async()=>{
 const requests=[],updates=[],errors=[];
 const feed=createAccountStatusFeed((path,options)=>new Promise((resolve,reject)=>requests.push({path,options,resolve,reject})),{
  update:(_id,state)=>updates.push(state),failed:(_id,error)=>errors.push(error.message),remove(){}
 });
 feed.setTargets(['a']);
 requests[0].reject(new Error('请重试'));
 await new Promise(done=>setImmediate(done));
 feed.poll();
 const start=feed.mutate('a',(request,initial)=>startAccountSync(request,'a','sync',initial));
 feed.setTargets([]);
 requests[1].resolve({sync:null});
 await assert.rejects(start,/当前账号/);
 assert.equal(requests.length,2);
 assert.deepEqual(errors,['请重试']);
 assert.deepEqual(updates,[]);
});

test('only a verified order receipt announces import; incomplete scopes, old workers and product jobs stay distinct',()=>{
 const completed={scope:'pending',state:'completed'};
 assert.equal(syncStateLabel(completed),'采集完成');
 assert.equal(syncStateLabel({...completed,importState:'unknown'}),'采集完成，入库状态待确认');
 assert.equal(syncStateLabel({...completed,importState:'pending'}),'采集完成，待入库');
 assert.equal(syncStateLabel({...completed,importState:'partial'}),'订单页已入库，待处理范围待核对');
 assert.equal(syncStateLabel({...completed,importState:'imported'}),'订单列表已入库');
 assert.equal(syncStateLabel({...completed,scope:'products',importState:'pending'}),'采集完成');
});
