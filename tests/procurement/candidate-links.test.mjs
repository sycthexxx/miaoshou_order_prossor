import test from 'node:test';
import assert from 'node:assert/strict';
import {fileURLToPath} from 'node:url';
import {build} from 'esbuild';
import {chromium} from 'playwright';

test('both candidate links stay visible and the selected 1688 link carries exactly this batch',async t=>{
 const root=fileURLToPath(new URL('../../',import.meta.url));
 const browser=await chromium.launch();
 t.after(()=>browser.close());
 const page=await browser.newPage();
 const bundle=await build({
  stdin:{resolveDir:root,contents:`
   import {createApp} from 'vue/dist/vue.esm-bundler.js';
   import View from './web/src/views/ProcurementView.js';
   const children=Object.fromEntries(Object.keys(View.components).map(key=>[key,{render:()=>null}]));
   createApp({...View,components:children},{account:'2',shop:'shop-2',api:window.fixtureAPI}).mount('#app');
  `},bundle:true,format:'iife',write:false,loader:{'.css':'empty'},
  define:{'process.env.NODE_ENV':'"production"','__VUE_OPTIONS_API__':'true','__VUE_PROD_DEVTOOLS__':'false','__VUE_PROD_HYDRATION_MISMATCH_DETAILS__':'false'}
 });
 await page.route('http://workbench.test/',route=>route.fulfill({body:'<div id="app"></div>',contentType:'text/html'}));
 await page.goto('http://workbench.test/');
 await page.evaluate(()=>{
  window.WebSocket=class{close(){}};
  const offer={key:'1688-A',source:'1688',sourceItemId:'980598180661',url:'https://detail.1688.com/offer/980598180661.html'};
  const pdd={key:'pdd-B',source:'yangkeduo',sourceItemId:'847680298472',url:'https://mobile.yangkeduo.com/goods.html?goods_id=847680298472'};
  const group={key:'unresolved:sample',title:'保暖裤',reason:'多个候选货源，待确认',products:[],source:{},image:{},sourceCandidates:[offer,pdd],quantity:18,
   variants:[{spec:'灰色,L',quantity:18,lines:[{packageId:'one',itemId:'sku',quantity:18}]}]};
  let lease;
  window.fixtureAPI=async(path,options={})=>{
   if(path.endsWith('/supplier-locks'))return lease?[structuredClone(lease)]:[];
   if(path.endsWith('/supplier-locks/0')){
    if(options.method==='DELETE'){lease=null;return}
    lease??={supplierId:0,leaseId:21,username:'员工'};
    return structuredClone(lease);
   }
   if(path==='/accounts/2/procurement/candidate-selection?gifts=0&shop=shop-2'){
    const body=JSON.parse(options.body);
    lease.candidateSelections={[group.key]:body.candidateKey};
    return body;
   }
   if(path.startsWith('/accounts/2/procurement?'))return {revision:1,createdAt:'2026-12-01T08:00:00Z',groups:[group],quantity:18,packages:1};
   throw Error(path);
  };
  document.documentElement.dataset.opProcurementBridgeReady='0.1.38';
 });
 await page.addScriptTag({content:bundle.outputFiles[0].text});
 await page.locator('.supplier-heading-toggle').click();
 await page.locator('.source-collapse-toggle').click();
 const offer=page.getByRole('link',{name:/1688 · 980598180661/});
 const pdd=page.getByRole('link',{name:/拼多多 · 847680298472/});
 assert.equal(await offer.getAttribute('data-op-procurement'),null);
 await page.getByRole('button',{name:'本次选用'}).first().click();
 await page.getByText(/请更新采购助手至 0.1.39/).waitFor();
 await offer.click();
 await page.getByText(/携带本次采购清单需要采购助手 0.1.39/).waitFor();
 assert.equal(await pdd.isVisible(),true);
 await page.evaluate(()=>{
  document.documentElement.dataset.opProcurementBridgeReady='0.1.39';
  document.documentElement.dataset.opProcurementCandidates='1';
  window.dispatchEvent(new Event('op-procurement-bridge-status'));
  document.addEventListener('click',event=>{
   const link=event.target.closest('a[data-op-procurement]');
   if(!link)return;
   event.preventDefault();event.stopImmediatePropagation();
   window.captured={payload:JSON.parse(link.dataset.opProcurement),lease:link.dataset.supplierLease};
  },{capture:true});
 });
 await offer.click();
 const {payload,lease}=await page.evaluate(()=>window.captured);
 assert.deepEqual([payload.candidateGroup,payload.candidateKey,payload.leaseId,lease],['unresolved:sample','1688-A',21,'21']);
 assert.deepEqual(payload.variants,[{spec:'灰色,L',quantity:18}]);
 assert.equal(await page.getByRole('link',{name:/打开货源 ↗/}).getAttribute('data-op-procurement'),JSON.stringify(payload));
 assert.equal(await pdd.getAttribute('data-op-procurement'),null);
 await page.getByRole('button',{name:'本次选用'}).click();
 await page.getByText('拼多多 · 847680298472',{exact:true}).waitFor();
 assert.equal(await offer.getAttribute('data-op-procurement'),null);
 assert.equal(await page.getByText('需求件数 18',{exact:true}).isVisible(),true);
 await page.getByRole('button',{name:'结束采购'}).click();
 await page.getByText('货源待确认件数 18',{exact:true}).waitFor();
});
