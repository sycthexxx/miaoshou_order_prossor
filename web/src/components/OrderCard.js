import {settlementMoney,settlementOrderLink} from '../lib/settlement.js';
import {computed,inject,ref} from 'vue/dist/vue.esm-bundler.js';
import SearchSelect from './SearchSelect.js';
import ProductImage from './ProductImage.js';
import {buyerPaymentAmounts,buyerPaymentCNY,buyerPaymentGMV,estimatedGMVPayout,estimatedMerchantFees} from '../lib/order-amount.js';
import OrderBuyerPayment from './OrderBuyerPayment.js';
const merchantFeeLabels={
 fee:'交易手续费',
 commission:'TikTok 平台佣金',
 referral:'推荐费',
 shipping:'商家运费',
 affiliate:'联盟佣金',
 tax:'税费',
 service:'服务费',
 adjustment:'调整和其他'
};
export default {
 components:{ProductImage,SearchSelect,OrderBuyerPayment},
 props:['order','shopLabel','suppliers','sellerMap','sourceKey','saving'],
 emits:['assign','pack','track'],
 setup(props,{emit}){
  const editing=ref({});
  const can=inject('hasPermission',()=>false);
  const statementLink=computed(()=>{
   const o=props.order,number=o.platformOrderSn||o.orderInfo?.platformOrderSn;
   return can('settlements')&&isTikTok.value&&o.accountId&&o.shopId&&number?settlementOrderLink(o.accountId,o.shopId,number):'';
  });
  const sellerName=source=>props.suppliers.find(s=>s.id===props.sellerMap[props.sourceKey(source)])?.name||'已指定卖家';
  function selectSeller(source,value){emit('assign',source,value,()=>{delete editing.value[props.sourceKey(source)]})}

  const money=(value,currency='')=>value===null||value===undefined||value===''?'—':`${currency} ${Number.isFinite(Number(value))?Number(value).toFixed(2):value}`;
  const buyerPayment=computed(()=>buyerPaymentAmounts(props.order.orderPackageAmountDetail,props.order.orderInfo));
  const gmv=computed(()=>buyerPaymentGMV(buyerPayment.value));
  const merchantFees=computed(()=>estimatedMerchantFees(props.order.orderPackageAmountDetail?.incomeDetail,props.order.site));
  const estimatedPayout=computed(()=>estimatedGMVPayout(gmv.value,merchantFees.value?.merchant));
  const buyerCurrency=computed(()=>props.order.currency||props.order.orderInfo?.currency);
  const buyerCNY=computed(()=>buyerCurrency.value&&buyerCurrency.value!=='CNY'
   ?buyerPaymentCNY({...buyerPayment.value,...merchantFees.value,gmv:gmv.value,estimatedPayout:estimatedPayout.value},props.order.orderPackageAmountDetail,props.order.orderInfo):{});
  const date=v=>v?String(v).replace('T',' ').replace(/\.\d+Z$/,''): '—';
  const safe=url=>/^https?:\/\//i.test(url||'')?url:null;
  const cancelled=computed(()=>props.order.salesOrderCancelled||props.order.appPackageStatus==='cancelled'||props.order.platformPackageStatus==='CANCELLED');
  const statusLabel=computed(()=>{
   if(cancelled.value)return '已取消';
   const order=props.order;
   if(String(order.isIsolation)==='1')return '已搁置';
   return order.appPackageStatusText||({
    unpaid:'未付款',pending:'平台处理中',wait_seller_send:'待发货',
    wait_receiver_confirm:'已发货',finished:'已完成',returned:'已退款'
   })[order.appPackageStatus]||'未知状态';
  });
  const platformStatus=code=>({
   UNPAID:'未付款',TO_FULFILL:'待发货',PROCESSING:'处理中',FULFILLING:'履约中',
   COMPLETED:'已完成',CANCELLED:'已取消',SHIPPED:'已发货',DELIVERED:'已送达'
  })[code]||code||'—';
  const purchaseStatus=code=>({
   wait_pay:'待付款',wait_send:'待发货',has_send:'已发货',has_sign:'已签收',cancel:'已取消'
  })[code]||code||'—';
  const isTikTok=computed(()=>String(props.order.platform).toLowerCase()==='tiktok');
  const hasWaybill=value=>!!value&&value!=='0'&&value!=='--';
  const track=(kind,number,company)=>emit('track',{kind,number,company,packageId:props.order.opOrderPackageId});
  return {track,hasWaybill,isTikTok,money,statementLink,settlementMoney,buyerPayment,buyerCurrency,buyerCNY,gmv,merchantFees,merchantFeeLabels,estimatedPayout,date,safe,editing,sellerName,selectSeller,cancelled,statusLabel,platformStatus,purchaseStatus};
 },
 template:`<article class="order-card">
 <header class="order-heading" :class="{'order-heading-cancelled':cancelled}"><strong>[{{order.platformName||order.platform}}<template v-if="order.siteName"> · {{order.siteName}}</template>]</strong><strong>{{shopLabel||order.shopName||order.platformShopName}}</strong><span class="order-number">{{order.platformOrderSn||order.orderInfo?.platformOrderSn}}</span><span class="status-pill" :class="{'status-pill-cancelled':cancelled}">{{statusLabel}}</span><span class="payment">支付途径：{{order.orderInfo?.paymentMethod||'—'}}</span><span class="record-id">本地 #{{order.id}}</span></header>
 <div class="order-packing-action"><button class="secondary" @click="$emit('pack',order)">提交代打包</button></div>
 <div class="order-content">
 <div class="products"><div v-for="item in order.items" :key="item.opOrderItemId" class="product-row">
 <ProductImage :item="item"/>
 <div class="product-description"><div class="product-title"><span :title="item.title">{{item.title||item.cnTitle||'未命名商品'}}</span><strong>×{{item.quantity}}</strong></div><dl><div><dt>产品规格(中)</dt><dd class="spec">{{item.skuSubCnName||'—'}}</dd></div><div><dt>产品规格(原)</dt><dd>{{item.skuSubName||'—'}}</dd></div><div><dt>产品单价</dt><dd>{{money(item.discountedPrice??item.originalPrice,order.currency)}}</dd></div><div><dt>平台SKU</dt><dd class="sku">{{item.platformSkuId||'—'}}</dd></div><div v-if="item.platformOuterSkuId"><dt>商家编码</dt><dd>{{item.platformOuterSkuId}}</dd></div></dl><div class="order-sources"><span v-if="item.sourceState==='not_synced'">货源：产品尚未同步</span><span v-else-if="item.sourceState==='empty'">货源：未填写</span><span v-else-if="item.sourceState==='unknown'">货源：字段未返回</span><div v-for="(source,index) in item.sourceList" :key="index"><a v-if="safe(source.sourceItemUrl)" :href="source.sourceItemUrl" target="_blank" rel="noopener noreferrer">{{source.source}}货源 · {{source.sourceItemId}}</a><span v-else>货源 {{source.sourceItemId}}（无链接）</span><div v-if="source.sourceItemId" class="order-supplier"><span>指定卖家</span><template v-if="sellerMap[sourceKey(source)]&&!editing[sourceKey(source)]"><strong class="assigned-seller">{{sellerName(source)}}</strong><button type="button" class="seller-edit" :disabled="saving" @click="editing[sourceKey(source)]=true">修改</button></template><template v-else><SearchSelect :model-value="sellerMap[sourceKey(source)]||0" :options="suppliers.filter(s=>s.platform===source.source).map(s=>({value:s.id,label:s.name}))" :disabled="saving" label="指定卖家" @change="selectSeller(source,$event)"/><button v-if="editing[sourceKey(source)]" type="button" class="seller-edit" :disabled="saving" @click="delete editing[sourceKey(source)]">取消</button></template><small v-if="!suppliers.length&&!saving">暂无卖家，请先同步全部订单提取。</small></div></div></div></div>
 </div></div>
 <div class="info-column amounts"><dl><div><dt>订单金额</dt><dd>{{money(order.orderPackageAmountDetail?.orderAmount??order.orderInfo?.orderAmount,order.currency)}}<small v-if="order.orderPackageAmountDetail?.CNYOrderAmount!=null">({{money(order.orderPackageAmountDetail.CNYOrderAmount,'CNY')}})</small></dd></div><div><dt>预估回款</dt><dd>{{money(order.orderPackageAmountDetail?.escrowAmount??order.orderInfo?.escrowAmount,order.currency)}}<small v-if="order.orderPackageAmountDetail?.CNYEscrowAmount!=null">({{money(order.orderPackageAmountDetail.CNYEscrowAmount,'CNY')}})</small></dd></div></dl></div>
 <div class="info-column buyer-payment">
 <OrderBuyerPayment :order="order"/>
 <dl>
  <div class="order-gmv"><dt>GMV</dt><dd><strong>{{money(gmv,buyerCurrency)}}</strong><small v-if="buyerCNY.gmv!=null">({{money(buyerCNY.gmv,'CNY')}})</small></dd></div>
 </dl>
 <details class="payment-breakdown merchant-fees" v-if="merchantFees">
  <summary title="商家承担的费用合计">商家费用<span>{{money(merchantFees.merchant,buyerCurrency)}}<small v-if="buyerCNY.merchant!=null"> ({{money(buyerCNY.merchant,'CNY')}})</small></span></summary>
  <dl>
   <template v-for="(label,key) in merchantFeeLabels" :key="key">
    <div v-if="key!=='referral'||order.site==='US'"><dt>{{label}}</dt><dd>{{money(merchantFees[key],buyerCurrency)}}<small v-if="buyerCNY[key]!=null">({{money(buyerCNY[key],'CNY')}})</small></dd></div>
   </template>
  </dl>
 </details>
 <dl v-else><div><dt>商家费用</dt><dd>—</dd></div></dl>
 <dl>
  <div class="order-estimated-payout" title="GMV 减去商家承担的费用合计"><dt>预计回款额</dt><dd><strong>{{money(estimatedPayout,buyerCurrency)}}</strong><small v-if="buyerCNY.estimatedPayout!=null">({{money(buyerCNY.estimatedPayout,'CNY')}})</small></dd></div>
  <div v-if="statementLink"><dt>账单净结算</dt><dd><a v-if="order.settlementTotals?.length" :href="statementLink" target="_blank" rel="noopener" title="查看订单结算明细"><strong v-for="t in order.settlementTotals" :key="t.currency">{{settlementMoney(t.net,t.currency)}}</strong></a><span v-else>暂无结算记录</span></dd></div>
 </dl></div>
 <div class="info-column"><dl><div><dt>收件地区</dt><dd>{{order.consigneeInfo?.countryName||order.orderInfo?.buyerCountryName||'—'}}</dd></div><div><dt>姓名</dt><dd>{{order.consigneeInfo?.name||'—'}}</dd></div><div><dt>省州/邮编</dt><dd>{{order.consigneeInfo?.state||'—'}} / {{order.consigneeInfo?.zipcode||'—'}}</dd></div></dl><div class="buyer-message"><span>买家留言</span><p>{{order.orderInfo?.buyerMessage||'无'}}</p></div></div>
 <div class="info-column logistics"><dl><div><dt>包裹号</dt><dd>{{order.appPackageNo||'—'}}</dd></div><div><dt>物流方式</dt><dd>{{order.logisticsAgentProductInfo?.productName||order.logisticsMethod||'—'}}</dd></div><div><dt>平台运单号</dt><dd><button v-if="isTikTok && order.opOrderPackageId && hasWaybill(order.logisticsNo)" class="text-button tracking-link" type="button"
  @click="track('platform',order.logisticsNo)"> {{order.logisticsNo}}</button><template v-else>{{order.logisticsNo||'未获取'}}</template></dd></div><div v-if="isTikTok"><dt>TikTok 包裹状态</dt><dd>{{platformStatus(order.platformPackageStatus)}}</dd></div><div v-if="order.headLogisticsNo"><dt>头程单号</dt><dd>{{order.headLogisticsNo}}</dd></div></dl><section v-if="order.firstMilePurchases?.length" class="order-first-mile">
 <strong>国内头程物流</strong>
 <dl v-for="purchase in order.firstMilePurchases" :key="purchase.id">
  <div><dt>{{purchase.platform||'采购单'}}</dt><dd>{{purchase.number||'—'}}</dd></div>
  <div><dt>采购状态</dt><dd>{{purchaseStatus(purchase.status)}}</dd></div>
  <div v-for="shipment in purchase.shipments" :key="shipment.company+':'+shipment.number"><dt>{{shipment.company||'国内快递'}}</dt><dd><button v-if="order.opOrderPackageId && shipment.traceId && hasWaybill(shipment.number) && shipment.number!==purchase.number"
    class="text-button tracking-link" type="button" @click="track('domestic',shipment.number,shipment.company)">{{shipment.number}}</button>
    <template v-else>{{shipment.number===purchase.number?'暂无单号':shipment.number||'暂无单号'}}</template>
    <small v-if="shipment.tracking" class="tracking-state">{{shipment.tracking.status}}</small></dd></div>
  <div v-if="!purchase.shipments.length"><dt>国内运单</dt><dd>暂无快递信息</dd></div>
 </dl>
 <small v-if="order.firstMileCapturedAt">妙手采集 {{new Date(order.firstMileCapturedAt).toLocaleString()}}</small>
 </section><p v-if="order.applyTrackingNoFailReason" class="failure">{{order.applyTrackingNoFailReason}}</p></div>
 <div class="info-column times"><dl><div><dt>下单</dt><dd>{{date(order.orderInfo?.gmtOrderStart)}}</dd></div><div><dt>付款</dt><dd>{{date(order.orderInfo?.gmtPay)}}</dd></div><div><dt>发货截止</dt><dd>{{date(order.gmtLastDelivery||order.orderInfo?.gmtLastDelivery)}}</dd></div><div><dt>取消截止</dt><dd>{{date(order.gmtLastCancel)}}</dd></div><div class="capture-time"><dt>本地采集</dt><dd>{{new Date(order.capturedAt).toLocaleString()}}</dd></div></dl></div>
 </div></article>`
};
