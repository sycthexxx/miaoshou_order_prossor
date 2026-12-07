import test from 'node:test';
import assert from 'node:assert/strict';
import {fileURLToPath} from 'node:url';
import {build} from 'esbuild';
import {chromium} from 'playwright';

test('workbench previews, confirms and restores settlement progress over the existing order feed',async t=>{
 const root=fileURLToPath(new URL('../../',import.meta.url));
 const bundle=await build({entryPoints:[root+'web/src/main.js'],bundle:true,format:'iife',write:false,loader:{'.css':'empty'},
  define:{'process.env.NODE_ENV':'"production"','__VUE_OPTIONS_API__':'true','__VUE_PROD_DEVTOOLS__':'false','__VUE_PROD_HYDRATION_MISMATCH_DETAILS__':'false'}});
 const browser=await chromium.launch();t.after(()=>browser.close());
 const page=await browser.newPage();
 const errors=[];page.on('pageerror',e=>errors.push(e.message));
 await page.addInitScript(()=>{
  window.feeds=[];
  window.WebSocket=class {constructor(url){this.url=String(url);window.feeds.push(this)}close(){}};
 });
 const shop={accountId:'1',shopId:'22',name:'Shop',alias:'1店'};
 const order='587008121669781453';
 const file='11月结算.xlsx',statement='77001',payment='3841657650709431639',laterPayment='3841657650709431640',missingPayment='3841657650709431641';
 const detailRequest=[],negativeRequests=[];
 let permissions=['settlements','settlement-import'],job=null,reportReads=0,analysisReads=0,statsReady=false;
 const metrics={currency:'MXN',orderNet:26908,adjustment:0,net:26908,paid:26908,negativeOrderNet:-38055,paidAmountCny:89729};
 const orderRows=[
  {...shop,...metrics,order,matched:true,date:'2026-11-30',orderPaidDate:'2026-11-02',
   payments:[{id:payment,available:true},{id:laterPayment,available:true},{id:missingPayment,available:false}],
   gmv:{byCurrency:{MXN:40400},cnyCents:13650}},
  {...shop,...metrics,order:'587008121669781454',matched:false,payments:[]},
  {...shop,...metrics,order:'587008121669781455',matched:true,payments:[],gmv:{byCurrency:{CNY:0},cnyCents:0}},
 ];
 const preview={currency:'MXN',orders:1,matched:1,pending:0,newStatements:1,newPayments:1,updatedPayments:0,duplicateStatements:0,conflicts:[],net:26908,newNet:26908,canImport:true};
 await page.route('http://workbench.test/**',async route=>{
  const url=new URL(route.request().url());
  const json=value=>route.fulfill({json:value});
  switch(url.pathname){
   case '/':return route.fulfill({contentType:'text/html',body:'<div id="app"></div><script src="/app.js"></script>'});
   case '/app.js':return route.fulfill({contentType:'application/javascript',body:bundle.outputFiles[0].text});
   case '/api/session':return json({id:1,roleId:1,username:'员工',permissions});
   case '/api/accounts':return json([{id:'1',name:'账号1'}]);
   case '/api/workspace/shops':return json([shop,{accountId:'1',shopId:'23',name:'Other',alias:'2店'}]);
   case '/api/workspace/settlements/progress': {
    const rows=[{...shop,employees:['小王','小卢'],month:'2026-11',orders:100,settled:30,cycleOrders:30,cycleDays:600},
     {accountId:'1',shopId:'23',month:'2026-11',orders:20,settled:0},
     {accountId:'1',shopId:'24',employees:['小陈'],month:'2026-11',orders:20,settled:5,payoutCny:12350},
     {accountId:'1',shopId:'25',employees:['小陈'],month:'2026-11',orders:20,settled:5,payoutCny:20025},
     {...shop,month:'2026-10',orders:10,settled:10,cycleOrders:10,cycleDays:100}];
    const selected=url.searchParams.get('shop');
    const data=selected?rows.filter(row=>row.shopId===selected):rows;
    return json(statsReady?{state:'ready',data}:{state:'calculating'});
   }
   case '/api/workspace/settlements/job':return json(job);
   case '/api/workspace/settlements/preview':
    assert.match(route.request().postData(),/name="file"/);
    assert.equal(url.search,'');
    job={id:'one',accountId:'1',shopId:'22',state:'queued',filename:file,version:1};
    return json(job);
   case '/api/workspace/settlements/import':
    assert.equal(url.searchParams.get('job'),'one');
    assert.equal(url.searchParams.size,1);
    assert.equal(route.request().postData(),null);
    job={...job,state:'saving',version:3};return json(job);
   case '/api/workspace/settlements': {
    reportReads++;
    if(url.searchParams.get('negative')==='1'){
     negativeRequests.push(Object.fromEntries(url.searchParams));
     return json({totals:[metrics],items:[{...orderRows[0],net:-38055}],count:1,page:1,pageSize:50});
    }
    const view=url.searchParams.get('view'),exact=url.searchParams.get('paymentId')||url.searchParams.get('statementId');
    if(exact){
     detailRequest.push(Object.fromEntries(url.searchParams));
     const record={...shop,currency:'MXN',statementId:statement,paymentId:url.searchParams.get('paymentId')||payment,date:'2026-11-30',status:'已付款',net:268089,paidAmount:89729};
     if(view!=='orders')return json({totals:[metrics],items:[record],count:1,page:1,pageSize:50});
    }
    const items=job?.state==='done'?orderRows:[];
    const gmvComparison=url.searchParams.get('snapshot')==='1'&&job?.state==='done'
     ?{gmv:40400,net:26908,orders:1,skipped:1}:undefined;
    const data={totals:job?.state==='done'?[metrics]:[],items,count:items.length,page:1,pageSize:50,gmvComparison};
    return json(url.searchParams.has('snapshot')?(statsReady?{state:'ready',data}:{state:'calculating'}):data);
   }
   case '/api/workspace/settlements/analysis': {
    analysisReads++;
    const group={...shop,key:'test-group',currency:'MXN',products:[{id:'123',name:'连衣裙',quantity:1}],count:2,min:100,max:200};
    const low={order,net:100,gross:100,fees:0,adjustment:0,buyerPaid:100};
    const high={...low,order:'587008121669781454',net:200,gross:200};
    return json(url.searchParams.has('group')?{selected:group,low,high,orders:[low,high],count:2,pageSize:20}:
     {groups:[group],orders:[],count:1,varied:1,pageSize:20});
   }
   case '/api/workspace/settlements/order':return json({totals:[metrics],lines:[
    {sku:'123',kind:'订单',product:'连衣裙',currency:'MXN',statementId:statement,paymentId:payment,status:'已付款',paymentCompleted:'2026-11-30',filename:file,row:2,net:33812,gross:40939,fees:-7127},
    {sku:'124',kind:'订单',product:'白袜',currency:'MXN',statementId:statement,paymentId:payment,status:'已付款',paymentCompleted:'2026-11-30',filename:file,row:3,net:-6904,gross:0,fees:-6904,isGift:true}
   ]});
   default:return route.fulfill({json:{error:'未知接口'},status:404});
  }
 });
 async function frame(revision,stats,extra={}){
  await page.evaluate(([v,stats,extra])=>window.feeds[0].onmessage({data:JSON.stringify({cursor:0,events:[],settlementRevision:String(v),settlementStatsRevision:stats,...extra})}),[revision,stats,extra]);
 }
 await page.goto('http://workbench.test/#/settlement-import');
 const form=page.getByRole('heading',{name:'导入 TikTok 结算账单'});
 await form.waitFor();
 assert.equal(await page.getByLabel('账单所属店铺').count(),0);
 const fileInput=page.locator('input[type=file]');
 await fileInput.setInputFiles({name:file,mimeType:'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',buffer:Buffer.from('fixture')});
 await page.getByRole('button',{name:'读取并核对'}).click();
 await page.getByText('等待处理',{exact:true}).waitFor();
 assert.deepEqual(await page.evaluate(()=>window.feeds.map(s=>new URL(s.url).pathname)),['/api/accounts/1/order-events/ws']);
 job={...job,state:'ready',version:2,result:preview};
 await frame(2);
 await page.getByText('匹配店铺 1店（Shop）',{exact:true}).waitFor();
 await page.getByRole('button',{name:'确认入账'}).click();
 await page.getByText('正在入账',{exact:true}).waitFor();
 job={...job,state:'done',version:4};
 await frame(4);
 await page.getByText('导入完成',{exact:true}).waitFor();
 await page.getByRole('heading',{name:'回款汇总'}).waitFor();
 await page.getByText('后台正在计算回款汇总…',{exact:true}).waitFor();
 statsReady=true;await frame(4,'1');
 assert.equal(await page.locator('.settlement-table').count(),0);
 const gmvComparison=page.getByRole('region',{name:'GMV 与结算'});
 await gmvComparison.getByText('MXN 404.00',{exact:true}).waitFor();
 await gmvComparison.getByText('66.6%',{exact:true}).waitFor();
 assert.match(await gmvComparison.innerText(),/1 单缺少可用的 MXN GMV/);
 const cards=page.locator('.settlement-metrics > div');
 await cards.filter({hasText:'负数结算额'}).getByText('MXN -380.55',{exact:true}).waitFor();
 assert.match(await cards.nth(2).innerText(),/赔付及调整/);
 assert.match(await cards.nth(3).innerText(),/负数结算额/);
 await cards.filter({hasText:'其中平台已付款'}).getByText('CNY 897.29',{exact:true}).waitFor();
 const cycle=page.getByRole('region',{name:'回款周期统计'});
 await cycle.getByText('17.5 天',{exact:true}).first().waitFor();
 assert.equal(await cycle.getByText('40 单参与统计',{exact:true}).count(),1);
 const uncounted=cycle.getByRole('row').filter({hasText:'2店（Other）'});
 assert.equal(await uncounted.getByText('—',{exact:true}).count(),1);
 const progress=page.getByRole('region',{name:'月度结算进度'});
 await progress.getByText('25%',{exact:true}).first().waitFor();
 await progress.getByText('30%',{exact:true}).first().waitFor();
 await progress.getByText('小王，小卢',{exact:true}).first().waitFor();
 await progress.getByText('未分配员工',{exact:true}).first().waitFor();
 const byEmployee=progress.getByRole('region',{name:'分员工'});
 const single=byEmployee.getByRole('listitem').filter({hasText:'小陈'});
 await single.getByText('10 / 40 单',{exact:false}).waitFor();
 await single.getByText('CNY 323.75',{exact:true}).waitFor();
 await progress.locator('.settlement-progress-columns > section').first()
  .getByRole('listitem').filter({hasText:'2026-11'}).getByText('CNY 323.75',{exact:true}).waitFor();
 await progress.getByText('CNY 123.50',{exact:true}).waitFor();
 assert.equal(await byEmployee.getByRole('link',{name:/^小王，小卢/}).count(),1);
 assert.equal(await byEmployee.getByRole('progressbar').count(),3);
 await progress.getByLabel('分员工月份').selectOption('2026-10');
 await byEmployee.getByText('100%',{exact:true}).waitFor();
 assert.equal(await progress.getByLabel('分店铺月份').inputValue(),'2026-11');
 await progress.getByLabel('分店铺月份').selectOption('2026-10');
 await progress.getByText('100%',{exact:true}).last().waitFor();
 await page.locator('#shop-select').selectOption({label:'1店'});
 await progress.getByText('30%',{exact:true}).first().waitFor();
 assert.equal(await progress.getByRole('heading',{name:'分店铺'}).count(),0);
 await page.getByLabel('日期口径').selectOption('paid');
 await page.getByLabel('开始日期').fill('2026-11-08');
 await cards.getByRole('link',{name:/查看负数结算订单/}).click();
 await page.getByText('仅显示负数结算订单',{exact:true}).waitFor();
 const negativeTable=page.locator('.settlement-table');
 await negativeTable.getByRole('columnheader',{name:'负数结算额'}).waitFor();
 assert.deepEqual(negativeRequests.at(-1),{view:'orders',page:'1',dateBy:'paid',account:'1',shop:'22',from:'2026-11-08',negative:'1',currency:'MXN'});
 assert.equal(await page.getByLabel('开始日期').inputValue(),'2026-11-08');
 await page.getByRole('link',{name:'清除筛选'}).click();
 await page.getByRole('heading',{name:'回款明细'}).waitFor();
 await page.getByText('仅显示负数结算订单',{exact:true}).waitFor({state:'detached'});
 await page.locator('#shop-select').selectOption({label:'全部授权店铺'});
 await page.getByRole('heading',{name:'回款明细'}).waitFor();
 assert.equal(await form.count(),0);
 assert.equal(await progress.count(),0);
 assert.equal(await cycle.count(),0);
 assert.equal(await page.locator('.settlement-metrics').count(),0);
 const table=page.locator('.settlement-table');
 await table.getByText('MXN 404.00',{exact:true}).waitFor();
 assert.deepEqual(await table.getByRole('columnheader').allTextContents(),['店铺','订单号','付款 ID','订单付款日期','最近结算','订单 GMV','本单净结算','本机订单']);
 const row=table.getByRole('row').filter({has:page.getByRole('button',{name:order,exact:true})});
 assert.equal(await row.locator('time[datetime="2026-11-02"]').textContent(),'2026-11-02');
 assert.equal(await table.getByTitle('暂无订单付款日期').count(),2);
 assert.equal(await row.getByText('折合 CNY 136.50',{exact:true}).count(),1);
 assert.equal(await row.getByText(missingPayment,{exact:false}).count(),1);
 assert.equal(await row.getByRole('button',{name:missingPayment}).count(),0);
 assert.equal(await row.getByText('待导入付款记录',{exact:true}).count(),1);
 assert.equal(await table.getByTitle('暂无订单 GMV').count(),1);
 assert.equal(await table.getByText('CNY 0.00',{exact:true}).count(),1);
 assert.equal(await table.getByText('折合 CNY 0.00',{exact:true}).count(),0);
 await row.getByRole('button',{name:laterPayment,exact:true}).click();
 await table.getByRole('columnheader',{name:'整批原币结算额'}).waitFor();
 assert.equal(await table.getByRole('columnheader',{name:'订单 GMV'}).count(),0);
 assert.equal(await table.getByRole('columnheader',{name:'订单付款日期'}).count(),0);
 assert.deepEqual([detailRequest.at(-1).account,detailRequest.at(-1).shop,detailRequest.at(-1).paymentId],['1','22',laterPayment]);
 await page.getByRole('button',{name:'返回上一级'}).click();
 await page.getByRole('button',{name:order}).click();
 const dialog=page.getByRole('dialog',{name:'订单结算明细'});
 await dialog.getByText('赠品',{exact:true}).waitFor();
 assert.equal(await dialog.getByText('MXN -69.04').count(),1);
 assert.equal(await dialog.locator('.settlement-detail-total').getByText('MXN 269.08').count(),1);
 assert.equal(await dialog.getByText('本单本次净结算').count(),1);
 await dialog.getByRole('button',{name:payment,exact:true}).click();
 await page.getByRole('columnheader',{name:'整批原币结算额'}).waitFor();
 await page.getByRole('button',{name:payment,exact:true}).click();
 await page.getByRole('columnheader',{name:'整张结算单净额'}).waitFor();
 await page.getByRole('button',{name:statement,exact:true}).click();
 await page.getByRole('button',{name:order,exact:true}).waitFor();
 assert.deepEqual(detailRequest.slice(-3).map(q=>[q.view,q.account,q.shop,q.paymentId??q.statementId]),
  [['payments','1','22',payment],['statements','1','22',payment],['orders','1','22',statement]]);
 for(let i=0;i<3;i++)await page.getByRole('button',{name:'返回上一级'}).click();
 await dialog.getByText('赠品',{exact:true}).waitFor();
 await dialog.getByRole('button',{name:'关闭'}).click();
 job={...job,state:'ready',version:5,result:{...preview,newStatements:0,newPayments:0,newNet:0,duplicateStatements:1}};
 await page.goto('http://workbench.test/#/settlement-import');
 await page.getByText('账单已导入，没有新增流水。').waitFor();
 assert.equal(await page.getByRole('button',{name:'确认入账'}).count(),0);
 job={...job,version:6,result:{...job.result,updatedStatements:1}};
 await frame(6);await page.getByRole('button',{name:'确认入账'}).waitFor();
 job={...job,state:'conflict',version:7,result:{...preview,conflicts:['结算单金额与既有流水不一致'],canImport:false}};
 await frame(7);await page.getByText('结算单金额与既有流水不一致').waitFor();
 permissions=['settlement-import'];const priorReads=reportReads;
 await page.reload();await page.getByText('结算单金额与既有流水不一致').waitFor();
 assert.equal(await page.getByRole('heading',{name:'回款汇总'}).count(),0);
 assert.equal(reportReads,priorReads);
 permissions=['settlements'];await page.reload();await page.getByRole('heading',{name:'回款汇总'}).waitFor();
 assert.equal(await form.count(),0);

 await page.getByRole('link',{name:'回款分析',exact:true}).click();
 await page.getByRole('button',{name:'查看对比',exact:true}).click();
 const comparison=page.locator('.settlement-analysis-comparison');
 await comparison.locator('summary').click();
 await frame(7,'1',{settlementLedgerRevision:0});
 await frame(7,'2',{settlementLedgerRevision:0,orderDataRevision:'sync',salesRevision:'sync',shopRevision:1});
 await frame(8,'3',{settlementLedgerRevision:0});
 assert.equal(analysisReads,2);
 assert.equal(await comparison.locator('table').isVisible(),true);
 const refresh=page.waitForResponse(r=>r.url().includes('/api/workspace/settlements/analysis?'));
 await frame(9,'4',{settlementLedgerRevision:1});
 assert.equal((await refresh).status(),200);
 await frame(9,'5',{settlementLedgerRevision:1});
 assert.equal(analysisReads,3);
 assert.deepEqual(errors,[]);
});
