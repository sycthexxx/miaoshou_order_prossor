import {nativeClient} from './native-request.mjs';

const origin='https://erp.91miaoshou.com';
const listPath=/\/searchCollectBoxDetail\/?$/;
const listEndpoint='/platform/tiktok/move/collect_box/searchCollectBoxDetail';

export async function readCollectBox(context,pause=ms=>new Promise(resolve=>setTimeout(resolve,ms))){
 const page=await context.newPage();
 const network=[];
 const track=(kind,url)=>{
  const u=new URL(url);
  if(u.origin===origin&&/collect|\/api\//i.test(u.pathname))network.push(kind+' '+u.pathname.split('/').at(-1));
  if(network.length>20)network.shift();
 };
 page.on?.('request',request=>{if(['xhr','fetch'].includes(request.resourceType()))track('请求',request.url())});
 page.on?.('requestfailed',request=>track(request.failure()?.errorText||'失败',request.url()));
 page.on?.('response',response=>{
  if(['xhr','fetch'].includes(response.request().resourceType()))track(response.status(),response.url());
  if(listPath.test(new URL(response.url()).pathname)){
   const u=new URL(response.url()), p=new URLSearchParams(response.request().postData()||u.search);
   network.push('列表 '+response.status()+' '+u.pathname+' 页码='+(p.get('pageNo')||'缺省')+' 状态='+(p.get('status')||'全部'));
  }
 });
 try{
  const fetchPage=async(action,pageNo,allowInitialStatus=false)=>{
   let lastRequest='';
   const [res]=await Promise.all([page.waitForResponse(r=>{
    if(!listPath.test(new URL(r.url()).pathname)||new URL(r.url()).origin!==origin)return false;
    const params=new URLSearchParams(r.request().postData()||new URL(r.url()).search);
    const requestPage=Number(params.get('pageNo')||1);
    lastRequest='页码 '+requestPage+'，状态 '+(params.get('status')||'全部');
    return (allowInitialStatus||!params.get('status'))&&requestPage===pageNo;
   },{timeout:30000}).catch(()=>{
    throw new Error('未收到采集箱第 '+pageNo+' 页的全部状态数据'+(lastRequest?'（最近请求 '+lastRequest+'）':''));
   }),action()]);
   const data=await res.json(), params=new URLSearchParams(res.request().postData()||new URL(res.url()).search);
   const size=Number(params.get('pageSize'));
   if(!res.ok()||data.result!=='success'||!Array.isArray(data.detailList)||
    !Number.isSafeInteger(data.total)||data.total<0||!Number.isSafeInteger(size)||size<1){
    throw new Error('妙手未返回有效的采集箱列表');
   }
   return {size,total:data.total,rows:data.detailList,status:params.get('status'),params};
  };
  const initial=await fetchPage(()=>page.goto(origin+'/tiktok/collect_box/items',{waitUntil:'domcontentloaded',timeout:45000}),1,true)
   .catch(error=>{
    if(!page.url().startsWith(origin+'/tiktok/collect_box/items'))throw new Error('采集箱打开后跳转离开，请在工作台的账户浏览器登录妙手并确认有 TikTok 采集箱权限');
    throw error;
   });
  const all=page.locator('label').filter({hasText:/^\s*全部\s*\([\d,]+\)\s*$/});
  try{await all.waitFor({timeout:25000})}
  catch{
   if(!page.url().startsWith(origin+'/tiktok/collect_box/items'))throw new Error('采集箱打开后跳转离开，请在工作台的账户浏览器登录妙手并确认有 TikTok 采集箱权限');
   throw new Error('采集箱未显示「全部」列表，请检查妙手登录、TiKTok 采集箱权限和页面是否加载完成');
  }
  let nativePage;
  if(initial.status){
   const orderPage=context.pages?.().find(p=>p.url().startsWith(origin+'/order/'));
   const client=orderPage&&await nativeClient(orderPage).catch(()=>null);
   if(client){
    const filters=Object.fromEntries(initial.params);
    nativePage=async pageNo=>{
     const data=await orderPage.evaluate(async({client,filters,pageNo,endpoint})=>{
      const module=await import(client.url);
      return await module[client.name]({url:endpoint,method:'POST',
       data:{...filters,status:'',pageNo,pageSize:200},timeout:30000});
     },{client,filters,pageNo,endpoint:listEndpoint});
     if(data?.result!=='success'||!Array.isArray(data.detailList)||!Number.isSafeInteger(data.total)||data.total<0){
      throw new Error('妙手未返回有效的全部状态采集箱列表');
     }
     return {size:200,total:data.total,rows:data.detailList};
    };
   }
  }
  let batch=initial;
  if(initial.status){
   batch= nativePage ? await nativePage(1) : await fetchPage(async()=>{
    const radio=all.locator('input[type=radio]');
    if(await radio.isChecked())await page.getByRole('button',{name:'搜索',exact:true}).click();
    else await all.getByText(/^全部\s*\(/).first().click();
   },1);
  }
  if(batch.total>batch.size&&batch.size!==200){
   await page.getByText(new RegExp('^'+batch.size+'条/页$')).click();
   batch=await fetchPage(()=>page.getByRole('option',{name:'200条/页',exact:true}).click(),1);
  }
  const {size,total}=batch;
  const items=new Map();
  for(let n=1;n<=Math.max(1,Math.ceil(total/size));n++){
   if(n>10000||batch.total!==total||batch.size!==size||
      batch.rows.length!==Math.min(size,Math.max(0,total-(n-1)*size))){
    throw new Error('采集箱在翻页时发生变化，请重新同步');
   }
   for(const row of batch.rows){
    const id=String(row.collectBoxDetailSiteId||'')||String(row.collectBoxDetailId||'');
    if(!/^\d+$/.test(id)||items.has(id))throw new Error('采集箱记录标识缺失或分页出现重复，请重新同步');
    const owner=String(row.ownerSubAccountAliasName||'').trim()||
     (row.subAppAccountId&&String(row.subAppAccountId)!=='0'?'子账号 ID '+row.subAppAccountId:'');
    const shops=new Map();
    for(const shop of Array.isArray(row.pubShopList)?row.pubShopList:[]){
     const shopId=String(shop?.shopId||'').trim();
     const name=String(shop?.platformShopName||'').trim()||
      String(shop?.shopNick||'').trim()||(shopId?'店铺 '+shopId:'');
     if(name)shops.set(shopId||name,name);
    }
    const publishedShops=[...shops.values()].join('、');
    items.set(id,{id,source:String(row.source||''),sourceId:String(row.sourceItemId||''),sourceUrl:String(row.sourceItemUrl||''),title:String(row.title||''),status:String(row.status||''),createdAt:String(row.gmtCreate||''),owner,publishedShops});
   }
   if(items.size===total)break;
   await pause(1000);
   batch=nativePage ? await nativePage(n+1) : await fetchPage(()=>page.getByRole('button',{name:'下一页',exact:true}).click(),n+1);
  }
  return [...items.values()];
 }catch(error){
  const visible=page.title&&await page.getByText(/加载失败|请求失败|访问受限|暂无数据|网络异常|登录失效/).first().isVisible().catch(()=>false);
  const title=page.title?await page.title().catch(()=>''):'';
  if(network.length)throw new Error(error.message+'；'+title+'；'+[...new Set(network)].sort((a,b)=>Number(b.startsWith('列表'))-Number(a.startsWith('列表'))).slice(0,12).join('，'));
  throw new Error(error.message+'；'+title+(visible?'；页面显示异常或暂无数据':'；未观察到列表网络请求'));
 }finally{await page.close().catch(()=>{})}
}
