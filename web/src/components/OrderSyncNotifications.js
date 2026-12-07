import {ref,inject,watch,onUnmounted} from 'vue/dist/vue.esm-bundler.js';

import {syncStateLabel} from '../lib/order-sync-batch.js';

export default {
 props:['accounts','states'],
 emits:['orders-changed','order-data-changed','sales-revision','settlement-revision','settlement-stats-revision','settlement-ledger-revision'],
 setup(props,{emit}){
  const notices=ref([]);
  const can=inject('hasPermission',()=>true);
  const noticeHost=inject('order-notice-host',ref(null));
  const observed=new Map(),timeouts=new Map();
  const eventFeeds=new Map();
  const voiceBlocked=ref(false),voiceQueue=[];
  let audio=null,disposed=false,statsRevision,ledgerRevision;
  const kinds={
   new_order:{label:'新订单',sound:'new_order'},
   in_cancel:{label:'取消中',sound:'after_sales_cancelled'},
   cancelled:{label:'已取消',sound:'after_sales_cancelled'}
  };
  function notify(key,text,persistent=false){
   notices.value.push({key,text});
   if(!persistent)timeouts.set(key,setTimeout(()=>dismiss(key),15000));
  }
  function playNext(){
   if(disposed||audio||!voiceQueue.length)return;
   const sound=voiceQueue.shift(),player=new Audio('/audio/'+sound+'.mp3');
   audio=player;
   function finish(){
    if(audio!==player)return;
    audio=null;
    playNext();
   }
   player.onended=finish;
   player.onerror=finish;
   player.play().catch(e=>{
    if(audio!==player||disposed)return;
    if(e.name!=='NotAllowedError'){finish();return}
    audio=null;
    if(!voiceQueue.includes(sound))voiceQueue.unshift(sound);
    voiceBlocked.value=true;
   });
  }
  function enableVoice(){voiceBlocked.value=false;playNext()}
  function shopLabel(shops){
   return shops?.map(({id,name,alias})=>alias&&name&&alias!==name?alias+'（'+name+'）':name||alias||'店铺 '+id).join('、')||'未识别店铺';
  }
  function announceChanges(account,events){
   const groups=new Map();
   for(const event of events){
    if(!Object.hasOwn(kinds,event.kind))continue;
    if(!groups.has(event.kind))groups.set(event.kind,[]);
    groups.get(event.kind).push(event);
   }
   for(const [kind,items] of groups){
    const {sound}=kinds[kind];
    const byShopAndSupplier=new Map();
    for(const item of items){
     const shop=shopLabel(item.shops);
     for(const supplier of item.suppliers?.length?item.suppliers:['未指定厂家']){
      const key=JSON.stringify([item.shops?.map(entry=>entry.id)||[],supplier]);
      if(!byShopAndSupplier.has(key))byShopAndSupplier.set(key,{shop,supplier,orders:new Set()});
      byShopAndSupplier.get(key).orders.add(item.orderNumber);
     }
    }
    for(const [key,{shop,supplier,orders}] of byShopAndSupplier){
     const count=orders.size===1?'一单':orders.size+' 单';
     const change=kind==='new_order'?'新增'+count:kind==='cancelled'?'取消'+count:count+'正在取消';
     notify('order/'+account.id+'/'+items[0].id+'/'+key,shop+' · '+supplier+' '+change,true);
    }
    if(!voiceQueue.includes(sound))voiceQueue.push(sound);
   }
   if(!voiceBlocked.value)playNext();
  }
  function connectEvents(account){
   const feed={cursor:null,socket:null,retry:null,attempt:0,orders:can('orders')};
   eventFeeds.set(account.id,feed);
   const active=()=>!disposed&&eventFeeds.get(account.id)===feed;
   function connect(){
    if(!active())return;
    const url=new URL('/api/accounts/'+encodeURIComponent(account.id)+'/order-events/ws',location.origin);
    url.protocol=url.protocol==='https:'?'wss:':'ws:';
    if(!feed.orders)url.searchParams.set('revisionsOnly','1');
    if(feed.cursor!==null)url.searchParams.set('after',feed.cursor);
    let firstFrame=true;
    const socket=new WebSocket(url);
    feed.socket=socket;
    socket.onopen=()=>{feed.attempt=0};
    socket.onmessage=({data})=>{
     if(!active())return;
     let result;
     try{result=JSON.parse(data)}catch{return}
     if(!Number.isSafeInteger(result.cursor)||!Array.isArray(result.events))return;
     if(can('settlement-import')&&typeof result.settlementRevision==='string'&&(firstFrame||feed.settlementRevision!==result.settlementRevision)){
      feed.settlementRevision=result.settlementRevision;
      emit('settlement-revision',account.id);
     }
     if(can('settlements')&&typeof result.settlementStatsRevision==='string'&&result.settlementStatsRevision!==statsRevision){
      statsRevision=result.settlementStatsRevision;
      emit('settlement-stats-revision');
     }
     const ledger=result.settlementLedgerRevision;
     if(can('settlements')&&Number.isSafeInteger(ledger)){
      if(ledgerRevision!==undefined&&ledger>ledgerRevision)emit('settlement-ledger-revision');
      ledgerRevision=Math.max(ledgerRevision??ledger,ledger);
     }
     firstFrame=false;
     const fresh=result.events.filter(event=>event.id>(feed.cursor??0));
     feed.cursor=result.cursor;
     const salesRevision=result.salesRevision??result.orderDataRevision;
     if(typeof salesRevision==='string'&&Number.isSafeInteger(result.shopRevision)&&
       (feed.salesRevision!==salesRevision||feed.shopRevision!==result.shopRevision)){
      feed.salesRevision=salesRevision;
      feed.shopRevision=result.shopRevision;
      emit('sales-revision',account.id,{orders:salesRevision,shops:result.shopRevision});
     }
     let invalidated=false;
     if(typeof result.orderDataRevision==='string'){
      if(feed.orderDataRevision!==result.orderDataRevision&&(result.orderDataRevision||feed.orderDataRevision)){
       emit('order-data-changed',account.id);
       invalidated=true;
      }
      feed.orderDataRevision=result.orderDataRevision;
     }
     if(fresh.length&&feed.orders&&can('orders')){
      announceChanges(account,fresh);
      if(!invalidated)emit('orders-changed',account.id);
     }
    };
    socket.onclose=()=>{
     if(active())feed.retry=setTimeout(connect,Math.min(15000,1000*2**Math.min(feed.attempt++,4)));
    };
   }
   connect();
  }
  function disconnectEvents(id){
   const feed=eventFeeds.get(id);
   eventFeeds.delete(id);
   clearTimeout(feed.retry);
   feed.socket?.close();
  }

  function dismiss(key){
   clearTimeout(timeouts.get(key));
   timeouts.delete(key);
   notices.value=notices.value.filter(n=>n.key!==key);
  }
  watch(()=>can('orders')&&can('sync')?props.accounts.map(account=>[account,props.states[account.id]?.sync]):[],rows=>{
   const ids=new Set(rows.map(([account])=>account.id));
   for(const id of observed.keys())if(!ids.has(id))observed.delete(id);
   for(const [account,job] of rows){
    if(!observed.has(account.id))observed.set(account.id,{since:Date.now()});
    const progress=observed.get(account.id);
    if(job?.state==='running')progress.startedAt=job.startedAt;
    if(job?.state!=='completed'||job.scope==='products')continue;
    const run=job.finishedAt||job.startedAt;
    const tracked=job.startedAt&&job.startedAt===progress.startedAt;
    if(!run||(!tracked&&!(Date.parse(run)>=progress.since)))continue;
    const label=syncStateLabel(job);
    const key='sync/'+account.id+'/'+run;
    if(progress.last===key+label)continue;
    progress.last=key+label;
    dismiss(key);
    const sourceName=job.scope==='pending'?'网页待处理订单':'网页全部订单';
    notify(key,account.name+' · '+sourceName+' · '+label);
   }
  },{immediate:true});
  watch([()=>props.accounts.map(a=>a.id).join(','),()=>can('orders')],()=>{
   const ids=new Set(props.accounts.map(a=>a.id));
   for(const [id,feed] of eventFeeds){
    if(ids.has(id)&&feed.orders===can('orders'))continue;
    disconnectEvents(id);
    for(const notice of notices.value){
     if(notice.key.startsWith('order/'+id+'/')||notice.key.startsWith('sync/'+id+'/'))dismiss(notice.key);
    }
   }
   for(const account of props.accounts)if(!eventFeeds.has(account.id))connectEvents(account);
  },{immediate:true});
  onUnmounted(()=>{disposed=true;for(const id of eventFeeds.keys())disconnectEvents(id);audio?.pause();audio=null;for(const t of timeouts.values())clearTimeout(t)});
  return {noticeHost,notices,dismiss,voiceBlocked,enableVoice};
 },
 template:`<Teleport :to="noticeHost || 'body'" :disabled="!noticeHost"><div class="sync-notifications" aria-live="polite" aria-relevant="additions">
  <div v-if="voiceBlocked"><strong>订单语音提醒待启用</strong><button type="button" @click="enableVoice">启用语音</button></div>
  <div v-for="notice in notices" :key="notice.key"><strong>{{notice.text}}</strong><button class="text-button" type="button" aria-label="关闭通知" @click="dismiss(notice.key)">×</button></div>
 </div></Teleport>`
};
