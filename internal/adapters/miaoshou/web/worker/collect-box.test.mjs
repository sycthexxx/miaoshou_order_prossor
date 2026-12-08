import assert from 'node:assert/strict';
import test from 'node:test';
import {readCollectBox} from './collect-box.mjs';

function fixture(pages){
 let current=0, closed=false;
 const page={
  goto:async()=>{},
  locator:()=>({filter:()=>({waitFor:async()=>{},locator:()=>({isChecked:async()=>true})})}),
  getByRole:()=>({click:async()=>{}}),
  getByText:()=>({click:async()=>{}}),
  waitForResponse:async predicate=>{
   const step=current++;
   const res={
    url:()=> 'https://erp.91miaoshou.com/api/platform/tiktok/move/collect_box/searchCollectBoxDetail',
    request:()=>({method:()=> 'POST',postData:()=> 'status=&pageSize=200&pageNo='+(step+1)}),
    ok:()=>true,
    json:async()=>({result:'success',total:pages.reduce((n,b)=>n+b.length,0),detailList:pages[step]})
   };
   assert.ok(predicate(res));
   return res;
  },
  close:async()=>{closed=true}
 };
 return {context:{newPage:async()=>page},closed:()=>closed};
}
const first=Array.from({length:200},(_,n)=>({collectBoxDetailSiteId:String(n+1),source:'1688',sourceItemId:'782516',ownerSubAccountAliasName:'选品组'}));
test('采集箱完整翻页后返回精简记录',async()=>{
 const published={...first[0],pubShopList:[
  {shopId:'1',platformShopName:'A店'},{shopId:'1',platformShopName:'A店'},{shopId:'2',shopNick:'B店'}
 ]};
 const draft={collectBoxDetailSiteId:'201',title:'末页',subAppAccountId:'42',collectBoxDetailShopList:[{shopId:'1',shopName:'A店'}]};
 const f=fixture([[published,...first.slice(1)],[draft]]);
 const rows=await readCollectBox(f.context,async()=>{});
 assert.equal(rows.length,201);
 assert.equal(rows[0].sourceId,'782516');
 assert.equal(rows[0].owner,'选品组');
 assert.equal(rows[0].publishedShops,'A店、B店');
 assert.equal(rows[200].title,'末页');
 assert.equal(rows[200].owner,'子账号 ID 42');
 assert.equal(rows[200].publishedShops,'');
 assert.ok(f.closed());
});
test('采集箱拒绝重复页并关闭临时标签',async()=>{
 const f=fixture([first,[first[0]]]);
 await assert.rejects(readCollectBox(f.context,async()=>{}),/出现重复/);
 assert.ok(f.closed());
});
