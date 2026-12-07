import {openJSONStream} from './json-stream.js';

// HTTP responses and WebSocket snapshots share the same per-scope revision.
export function procurementSnapshotGate(account,gifts){
 let revision=-1;
 return (summary,incomingAccount,incomingGifts)=>{
  if(String(incomingAccount)!==String(account)||incomingGifts!==gifts||!Array.isArray(summary?.groups)||!Number.isSafeInteger(summary.revision)||summary.revision<0||summary.revision<=revision)return false;
  revision=summary.revision;return true;
 };
}

export function procurementStream({account,gifts,shop='',onSnapshot,onStatus,...connection}){
 const params=new URLSearchParams({gifts:gifts?'1':'0'});
 if(shop)params.set('shop',shop);
 return openJSONStream(`/api/accounts/${encodeURIComponent(account)}/procurement/ws?${params}`,{
  ...connection,
  onConnecting:()=>onStatus('正在连接采购汇总实时更新…'),
  onDisconnect:()=>onStatus('实时连接中断，正在重连；重新连接后读取完整汇总。'),
  onMessage:message=>{
   if(message?.type!=='procurement_snapshot'||String(message.account)!==String(account)||message.gifts!==gifts||(message.shop||'')!==shop)return false;
   onStatus('采购汇总实时更新已连接');
   onSnapshot(message.summary,message.account,message.gifts);
   return true;
  }
 });
}
