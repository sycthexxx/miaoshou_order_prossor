const numberFormat=new Intl.NumberFormat('zh-CN',{minimumFractionDigits:2,maximumFractionDigits:2});
export function settlementMoney(cents,currency=''){
 if(!Number.isSafeInteger(cents))return '—';
 return (currency?currency+' ':'')+numberFormat.format(cents/100);
}
export function settlementOrderLink(account,shop,order){
 return '#/settlements?'+new URLSearchParams({account,shop,order});
}

export async function readSettlementSnapshot(api,url,signal){
 // The WebSocket normally causes an immediate reread. Poll only while a job is
 // pending so reconnects and missed events can still finish the current view.
 while(!signal.aborted){
  const snapshot=await api(url,{signal});
  if(snapshot.state==='ready')return snapshot.data;
  if(snapshot.state!=='calculating')throw new Error('统计读取失败，请刷新重试');
  await new Promise(resolve=>setTimeout(resolve,2000));
 }
}
