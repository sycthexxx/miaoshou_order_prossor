import {computed} from 'vue/dist/vue.esm-bundler.js';
import {buyerPaymentAmounts,buyerPaymentCNY} from '../lib/order-amount.js';

const labels={
 originalPrice:'产品原价',
 sellerDiscount:'商家产品折扣',
 platformDiscount:'TikTok 产品折扣',
 shippingPaid:'买家实付运费',
 sellerShippingDiscount:'商家运费折扣',
 platformShippingDiscount:'TikTok 运费折扣'
};

export default {
 props:['order','expanded'],
 setup(props){
  const amount=computed(()=>props.order.orderPackageAmountDetail);
  const buyer=computed(()=>buyerPaymentAmounts(amount.value,props.order.orderInfo));
  const currency=computed(()=>props.order.currency||props.order.orderInfo?.currency);
  const cny=computed(()=>currency.value&&currency.value!=='CNY'?buyerPaymentCNY(buyer.value,amount.value,props.order.orderInfo):{});
  const money=(value,code)=>value==null||value===''?'—':(code?code+' ':'')+(Number.isFinite(Number(value))?Number(value).toFixed(2):value);
  return {buyer,currency,cny,money,labels};
 },
 template:`<component :is="expanded?'div':'details'" class="payment-breakdown">
  <component :is="expanded?'div':'summary'" class="payment-breakdown-label">买家实付款<span>{{money(buyer.paid,currency)}}<small v-if="cny.paid!=null">({{money(cny.paid,'CNY')}})</small></span></component>
  <dl>
   <div v-for="(label,key) in labels" :key="key"><dt>{{label}}</dt><dd>{{money(buyer[key],currency)}}<small v-if="cny[key]!=null">({{money(cny[key],'CNY')}})</small></dd></div>
  </dl>
 </component>`
};
