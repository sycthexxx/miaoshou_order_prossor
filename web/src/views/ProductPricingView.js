import {computed,reactive} from 'vue/dist/vue.esm-bundler.js';
import {estimatePricing,buyerPaymentRate,buyerPaymentOffset} from '../lib/product-pricing.js';
import './settlements.css';

export default {
 setup() {
  const fields = [
   {key:'productCost',label:'产品成本（CNY）',min:0,step:0.01},
   {key:'firstMile',label:'头程运费（CNY）',min:0,step:0.01},
   {key:'margin',label:'目标利润率（%）',min:0,step:0.01,max:99.99},
   {key:'exchange',label:'换算汇率（1 CNY 合多少 MXN）',min:0.0001,step:0.0001},
   {key:'weight',label:'整包计费重量（含赠品）',min:0.01,step:0.01},
   {key:'freightRate',label:'平台总运费单价（MXN / 重量单位）',min:0,step:0.0001},
   {key:'buyerFreight',label:'买家支付运费（MXN）',min:0,step:0.01},
   {key:'freightRelief',label:'平台运费减免（MXN）',min:0,step:0.01}
  ];
  const form = reactive({
   productCost:'', firstMile:0, margin:20, exchange:'', weight:'',
   freightRate:0.31, buyerFreight:0, freightRelief:0
  });
  const result = computed(() => fields.some(({key}) => form[key] === '') ? null : estimatePricing(form));
  const amount = new Intl.NumberFormat('zh-CN',{minimumFractionDigits:2,maximumFractionDigits:2});
  const ivaRate = buyerPaymentRate.toFixed(5), ivaOffset = buyerPaymentOffset.toFixed(5);
  const intermediate = new Intl.NumberFormat('zh-CN',{minimumFractionDigits:2,maximumFractionDigits:7});
  return {fields,form,result,amount,ivaRate,ivaOffset,intermediate};
 },
 template:`<section class="settlements">
  <section class="panel">
   <h2>商品定价</h2>
   <p class="settlement-muted">按每单 1 件正品试算。有赠品时，请把赠品成本计入产品成本，重量填写整包计费重量。</p>
   <form class="settlement-filters" @submit.prevent>
    <label v-for="field in fields" :key="field.key">{{field.label}}
     <input v-model.number="form[field.key]" type="number" :min="field.min" :max="field.max" :step="field.step" required>
    </label>
   </form>
   <p class="settlement-muted">头程运费计入成本。平台总运费按整包重量 × 运费单价估算，默认每单位 0.31 MXN。利润率按（预估净回款 − 成本）÷ 售价计算。</p>
   <div aria-live="polite">
    <p v-if="!result" class="settlement-muted">填写产品成本、汇率和整包重量后自动试算。</p>
    <p v-else-if="result.error" class="error">{{result.error}}</p>
    <template v-else>
     <div class="settlement-metrics">
      <div><span>建议最低售价</span><b data-pricing-price>MXN {{amount.format(result.price)}}</b></div>
      <div><span>预估净回款</span><b>MXN {{amount.format(result.payout)}}</b></div>
      <div><span>预估单笔利润</span><b>MXN {{amount.format(result.profit)}}</b></div>
      <div><span>预计利润率</span><b>{{amount.format(result.margin)}}%</b></div>
     </div>
     <p class="settlement-muted">总成本 MXN {{amount.format(result.cost)}} · 预估平台总运费 MXN {{amount.format(result.freight)}} · 预估商家运费净额 MXN {{amount.format(result.merchantFreight)}}</p>
     <section aria-labelledby="pricing-buyer-title">
      <h3 id="pricing-buyer-title">买家付款明细（预估）</h3>
      <div class="settlement-metrics">
       <div><span>商品实付</span><b>MXN {{amount.format(result.price)}}</b></div>
       <div><span>买家支付运费</span><b>MXN {{amount.format(result.buyerFreight)}}</b></div>
       <div><span>买家总实付</span><b>MXN {{amount.format(result.buyerPaid)}}</b></div>
      </div>
     </section>
     <section aria-labelledby="pricing-iva-title">
      <h3 id="pricing-iva-title">进口 IVA 计算过程</h3>
      <ol class="settlement-muted">
       <li>买家总实付 = {{amount.format(result.price)}} + {{amount.format(result.buyerFreight)}} = {{amount.format(result.buyerPaid)}} MXN</li>
       <li>代入公式 = {{ivaRate}} × {{amount.format(result.buyerPaid)}} − {{ivaOffset}} = {{intermediate.format(result.rawIVA)}} MXN</li>
       <li>四舍五入到整数，最低为 0。<strong>预估进口 IVA 为 {{amount.format(result.deduction)}} MXN</strong></li>
      </ol>
     </section>
    </template>
   </div>
   <details class="settlement-analysis-comparison">
    <summary>回款公式与定价口径</summary>
    <p>预估净回款 = 0.86 × 账单成交额 + 商家运费净额 − 0.06 × 买家支付运费 − 6 × 正品件数 − MAX(0, ROUND({{ivaRate}} × 买家总实付 − {{ivaOffset}}, 0))</p>
    <p>商品实付按折扣后的商品成交价估算。商家运费净额按买家支付运费加平台运费减免，再扣预估平台总运费计算。适用前提为无额外优惠、退款或联盟佣金。</p>
   </details>
  </section>
 </section>`
};
