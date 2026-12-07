const feeFields = [
 '商家运费','TikTok Shop 佣金费','SFP 服务费','每件成交商品的费用',
 '进口 IVA','IVA','ISR','进口关税','反倾销税',
 '联盟佣金','联盟佣金保证金','联盟佣金退款','联盟店铺广告佣金',
 '联盟服务商佣金','联盟服务商店铺广告佣金','GMV Max 广告费'
];

export function orderFeeGroups(lines, scope) {
 const groups=new Map();
 for (const line of lines) {
  if (scope.currency && line.currency!==scope.currency) continue;
  if (!scope.includeAliases && (scope.adjustment ? line.orderNumber!=='' || line.transactionId!==scope.order : line.orderNumber!==scope.order)) continue;
  if (scope.statementId && line.statementId!==scope.statementId) continue;
  if (scope.paymentId && line.paymentId!==scope.paymentId) continue;
  if (scope.query && ![line.orderNumber,line.transactionId,line.statementId,line.paymentId].some(value=>value?.includes(scope.query))) continue;
  const date=scope.dateBy==='paid'?line.paymentCompleted:line.date;
  if (scope.dateBy==='paid' && line.status!=='已付款') continue;
  if ((scope.from && (!date || date<scope.from)) || (scope.to && (!date || date>scope.to))) continue;

  if (!groups.has(line.currency)) groups.set(line.currency,{currency:line.currency,total:0,amounts:new Map()});
  const group=groups.get(line.currency);
  group.total+=line.fees;
  for (const name of feeFields) {
   const value=Number(String(line.fields?.[name]??'').replaceAll(',',''));
   if (Number.isFinite(value) && value!==0) {
    group.amounts.set(name,(group.amounts.get(name)||0)+Math.round(value*100));
   }
  }
 }
 return Array.from(groups.values(),({currency,total,amounts})=>{
  const items=feeFields.filter(name=>amounts.get(name)).map(name=>[name,amounts.get(name)]);
  const other=total-items.reduce((sum,[,amount])=>sum+amount,0);
  if (other!==0) items.push(['其他费用（账单差额）',other]);
  return {currency,total,items};
 });
}
