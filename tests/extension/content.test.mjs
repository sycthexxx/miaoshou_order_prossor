import {test} from 'node:test';
import assert from 'node:assert/strict';
import {fileURLToPath} from 'node:url';
import {chromium} from 'playwright';

test('offer panel selects a matching account, binds writes to its task, and clears the panel on employee change',async t=>{
 const browser=await chromium.launch();
 t.after(()=>browser.close());
 const page=await browser.newPage();
 const errors=[];
 page.on('pageerror',error=>errors.push(error.message));
 const url='https://detail.1688.com/offer/100.html';
 await page.route(url,route=>route.fulfill({contentType:'text/html',body:'<!doctype html><html><body></body></html>'}));
 await page.goto(url);
 await page.evaluate(()=>{
  const attach=Element.prototype.attachShadow;
  Element.prototype.attachShadow=function(){return attach.call(this,{mode:'open'})};
  window.requests=[];
  window.employee='first';
  window.chrome||={};
  window.chrome.runtime={id:'helper',getManifest:()=>({version:'test'}),
   onMessage:{addListener:fn=>{window.sessionChanged=()=>fn({type:'PLUGIN_SESSION_CHANGED'},{id:'helper'})}},
   sendMessage:async message=>{
    window.requests.push(message);
    if(message.type==='GET_PROCUREMENT'){
     if(window.employee==='second')return {ok:true,reason:'当前账号没有此货源的采购需求。'};
     if(message.refresh)return new Promise(resolve=>{window.finishOldLookup=resolve});
     if(!message.account)return {ok:true,choices:[{account:'1',name:'甲账号',busy:true},{account:'2',name:'乙账号'}]};
     return {ok:true,task:{direct:true,taskId:'selected-task',account:'2',accountName:'乙账号',offerId:'100',title:'员工甲的采购清单',createdAt:Date.now(),variants:[{spec:'黑色,M',quantity:1}]}};
    }
    if(message.type==='GET_PROCUREMENT_MAPPING')return {ok:true,result:{revision:0,mapping:OPMappings.empty()}};
    if(message.type==='REPORT_SUPPLIER')return {ok:true,result:{supplierName:message.name}};
    return {ok:true};
   }
  };
  window.chrome.storage={local:{get:async()=>({})}};
 });
 for(const name of ['core','mappings','adapter','supplier','source-status','content']){
  await page.addScriptTag({path:fileURLToPath(new URL('../../extensions/procurement-helper/'+name+'.js',import.meta.url))});
 }
 const button=name=>page.getByRole('button',{name,exact:true});
 await button('乙账号').waitFor();
 assert.equal(await button('甲账号 · 正在采购').isDisabled(),true);
 await button('乙账号').click();
 const title=page.getByText('员工甲的采购清单',{exact:true});
 await title.waitFor();
 await page.getByLabel('厂家或店铺名称').fill('北京服装厂');
 await button('回传厂家').click();
 const requests=await page.evaluate(()=>window.requests);
 for(const type of ['GET_PROCUREMENT_MAPPING','REPORT_SUPPLIER']){
  const msg=requests.find(m=>m.type===type);
  assert.equal(msg?.account,'2');
  assert.equal(msg.taskId,'selected-task');
 }
 await button('重新查询').click();
 await page.waitForFunction(()=>typeof window.finishOldLookup==='function');
 assert.equal(await title.count(),0);
 await page.evaluate(()=>{
  window.employee='second';
  window.sessionChanged();
  window.finishOldLookup({ok:true,choices:[{account:'1',name:'旧账号'}]});
 });
 await page.getByText('当前账号没有此货源的采购需求。',{exact:true}).waitFor();
 assert.equal(await button('旧账号').count(),0);
 await button('插件设置').click();
 assert.equal(await page.evaluate(()=>window.requests.at(-1).type),'OPEN_PLUGIN_SETTINGS');
 assert.deepEqual(errors,[]);
});

test('two saved aliases for one supplier SKU read and fill the combined demand once',async t=>{
 const browser=await chromium.launch();
 t.after(()=>browser.close());
 const page=await browser.newPage();
 page.setDefaultTimeout(5000);
 await page.setContent(`
  <section><h3>颜色</h3><button aria-pressed="true">黑色</button><button aria-pressed="false">酒红色</button></section>
  <h3>尺码</h3>
  <section data-color="黑色">
   <div class="expand-view-item"><span class="item-label">XL</span><input id="black-xl" type="number" value="0"></div>
   <div class="expand-view-item"><span class="item-label">L</span><input id="black-l" type="number" value="0"></div>
  </section>
  <section data-color="酒红色" hidden>
   <div class="expand-view-item"><span class="item-label">XL</span><input id="red-xl" type="number" value="0"></div>
  </section>`);
 for(const name of ['core','mappings','adapter','supplier','source-status']){
  await page.addScriptTag({path:fileURLToPath(new URL('../../extensions/procurement-helper/'+name+'.js',import.meta.url))});
 }
 await page.evaluate(()=>{
  // Run the production panel on this offline fixture.
  OPProcurement.offerId=()=> '100';
  const attach=Element.prototype.attachShadow;
  Element.prototype.attachShadow=function(){return attach.call(this,{mode:'open'})};
  for(const button of document.querySelectorAll('button[aria-pressed]')){
   button.onclick=()=>{
    for(const other of document.querySelectorAll('button[aria-pressed]'))other.setAttribute('aria-pressed',String(other===button));
    for(const list of document.querySelectorAll('[data-color]'))list.hidden=list.dataset.color!==button.textContent;
   };
  }
  window.writes=[];
  document.addEventListener('input',event=>{
   if(event.target.matches('input[type="number"]'))window.writes.push([event.target.id,event.target.value]);
  });
  window.chrome||={};
  chrome.runtime={id:'helper',getManifest:()=>({version:'test'}),onMessage:{addListener(){}},
   sendMessage:async message=>{
    if(message.type==='GET_PROCUREMENT')return {ok:true,task:{taskId:'shared',account:'2',offerId:'100',title:'外套',createdAt:Date.now(),variants:[
     {spec:'Negro, XL',quantity:1},{spec:'黑色,XL',quantity:2},{spec:'黑色,L',quantity:4},{spec:'酒红色,XL',quantity:5}]}};
    if(message.type==='GET_PROCUREMENT_MAPPING')return {ok:true,result:window.savedMapping};
    if(message.type==='PUT_PROCUREMENT_MAPPING'){
     window.savedMapping={revision:message.revision+1,mapping:message.mapping};
     return {ok:true,result:window.savedMapping};
    }
    return {ok:true};
   }
  };
  window.savedMapping={revision:14,mapping:{version:2,colors:{negro:'黑色','黑色':'黑色','酒红色':'酒红色'},skus:{}}};
  chrome.storage={local:{get:async()=>({})}};
 });
 await page.addScriptTag({path:fileURLToPath(new URL('../../extensions/procurement-helper/content.js',import.meta.url))});
 const panel=page.locator('#op-procurement-helper');
 await panel.getByText(/已读取映射.*v14/).waitFor();
 const row=panel.locator('.row').filter({hasText:'Negro, XL'});
 const fill=row.getByRole('button',{name:'填入合计 3 件',exact:true});
 await row.getByText('本行需 1 件 · 合计需 3 件',{exact:true}).waitFor();
 const other=panel.locator('.row').filter({has:page.getByText('原规格：黑色,XL',{exact:true})});
 await other.getByText('本行需 2 件 · 合计需 3 件',{exact:true}).waitFor();
 await fill.click();
 await panel.getByRole('button',{name:'一键填入全部',disabled:false}).waitFor();
 assert.equal(await page.locator('#black-xl').inputValue(),'3');
 assert.deepEqual(await page.evaluate(()=>window.writes),[['black-xl','3']]);
 await row.locator('.status').filter({hasText:'数量一致'}).waitFor();
 await other.getByText('合计已选 3',{exact:true}).waitFor();
 await other.locator('.status').filter({hasText:'数量一致'}).waitFor();
 assert.equal(await page.locator('#black-l').inputValue(),'0');
 assert.equal(await page.locator('#red-xl').inputValue(),'0');

 await page.evaluate(()=>{document.querySelector('#black-xl').value='0';window.writes=[]});
 await panel.getByRole('button',{name:'一键填入全部'}).click();
 await panel.locator('.fill-summary').filter({hasText:/已填入/}).waitFor();
 assert.match(await panel.locator('.fill-summary').innerText(),/已填入 3 个规格 · 0 个未成功/,
  (await panel.locator('.row .notice').allTextContents()).join(' / '));
 const batchWrites=await page.evaluate(()=>window.writes);
 assert.deepEqual(batchWrites.sort(),[['black-l','4'],['black-xl','3'],['red-xl','5']]);

 await page.getByRole('button',{name:'黑色',exact:true}).click();
 await page.evaluate(()=>{
  const xl=document.querySelector('#black-xl');
  xl.value='0';
  const copy=xl.parentElement.cloneNode(true);
  copy.querySelector('input').id='ambiguous-xl';
  copy.querySelector('input').value='8';
  xl.parentElement.after(copy);
  window.writes=[];
 });
 await fill.click();
 await row.locator('.notice').filter({hasText:/数量|规格/}).waitFor();
 assert.equal(await page.locator('#black-xl').inputValue(),'0');
 assert.equal(await page.locator('#ambiguous-xl').inputValue(),'8');
 assert.deepEqual(await page.evaluate(()=>window.writes),[]);

 // Change one original SKU to a different supplier size without reopening the panel.
 await page.evaluate(()=>{
  document.querySelector('#ambiguous-xl').parentElement.remove();
  const sizeRow=document.querySelector('#black-l').parentElement.cloneNode(true);
  const input=sizeRow.querySelector('input');
  input.id='red-l';input.value='0';
  document.querySelector('[data-color="酒红色"]').append(sizeRow);
 });
 await row.getByRole('button',{name:'规格映射'}).click();
 const alias=row.getByLabel('Negro, XL 对应的1688规格');
 await alias.fill('酒红色,L');
 await alias.press('Tab');
 await panel.getByText('映射已保存 · v15',{exact:true}).waitFor();
 await row.getByText('需 1 件',{exact:true}).waitFor();
 await other.getByText('需 2 件',{exact:true}).waitFor();
 await row.getByRole('button',{name:'填入 1 件',exact:true}).click();
 await panel.getByRole('button',{name:'一键填入全部',disabled:false}).waitFor();
 assert.deepEqual(await page.evaluate(()=>window.writes),[['red-l','1']]);
 assert.equal(await page.locator('#black-xl').inputValue(),'0');
});

test('a candidate batch fills its 18 units once and stops before touching inputs after the lease ends', async t => {
 const browser = await chromium.launch();
 t.after(() => browser.close());
 const page = await browser.newPage();
 page.setDefaultTimeout(5000);
 await page.setContent(`
  <section><h3>颜色</h3><button aria-pressed="true">黑色</button></section>
  <div class="expand-view-item"><span class="item-label">XL</span><input type="number" value="0"></div>
  <div class="expand-view-item"><span class="item-label">L</span><input type="number" value="0"></div>`);
 const scriptPath = name => fileURLToPath(new URL('../../extensions/procurement-helper/'+name+'.js',import.meta.url));
 for (const name of ['core','mappings','adapter','supplier','source-status']) await page.addScriptTag({path:scriptPath(name)});
 await page.evaluate(() => {
  OPProcurement.offerId=()=> '100';
  const attach=Element.prototype.attachShadow;
  Element.prototype.attachShadow=function(){return attach.call(this,{mode:'open'})};
  window.permit=true;
  window.checks=0;
  window.chrome||={};
  chrome.storage={local:{get:async()=>({})}};
  chrome.runtime={
   id:'helper',getManifest:()=>({version:'test'}),onMessage:{addListener(){}},
   sendMessage:async m=>{
    if(m.type==='GET_PROCUREMENT')return {ok:true,task:{taskId:'picked',candidateGroup:'unresolved:group',candidateKey:'1688:100',leaseId:73,offerId:'100',account:'2',createdAt:Date.now(),title:'裤子',variants:[{spec:'黑色,XL',quantity:7},{spec:'黑色,L',quantity:11}]}};
    if(m.type==='GET_PROCUREMENT_MAPPING')return {ok:true,result:{revision:1,mapping:{version:2,colors:{'黑色':'黑色'},skus:{}}}};
    if(m.type==='CHECK_PROCUREMENT_TASK'){
     window.checks++;
     return window.permit?{ok:true}:{ok:false,error:'厂家操作权已结束'};
    }
    return {ok:true};
   }
  };
 });
 await page.addScriptTag({path:scriptPath('content')});
 const panel=page.locator('#op-procurement-helper');
 await panel.getByText('本次选用 · 共需 18 件',{exact:true}).waitFor();
 const fill=panel.getByRole('button',{name:'一键填入全部'});
 await fill.click();
 await panel.getByText(/已填入 2 个规格 · 0 个未成功/).waitFor();
 const fields=page.locator('.expand-view-item input');
 assert.deepEqual(await fields.evaluateAll(inputs=>inputs.map(i=>i.value)),['7','11']);
 assert.equal(await page.evaluate(()=>window.checks),1);
 await fields.evaluateAll(inputs=>{window.permit=false;for(const input of inputs)input.value='0'});
 await fill.click();
 await panel.getByText(/已填入 0 个规格 · 2 个未成功/).waitFor();
 assert.equal(await panel.getByText('厂家操作权已结束',{exact:true}).count(),2);
 assert.deepEqual(await fields.evaluateAll(inputs=>inputs.map(i=>i.value)),['0','0']);
 assert.equal(await page.evaluate(()=>window.checks),2);
});
