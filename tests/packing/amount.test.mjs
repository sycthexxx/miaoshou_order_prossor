import test from 'node:test';
import assert from 'node:assert/strict';
import {buyerPaymentAmounts,buyerPaymentCNY,buyerPaymentGMV,estimatedGMVPayout,estimatedMerchantFees,orderAmountColumns} from '../../web/src/lib/order-amount.js';

test('estimated payout deducts the signed merchant costs and requires a saved fee estimate',()=>{
 const fees=estimatedMerchantFees({estFeeTaxAmount:'-42.38',estShippingCostAmount:'0.00',buyerPaidShippingFee:88,actualShippingFeeAmount:-88});
 assert.equal(fees.merchant,-130.38);
 assert.equal(fees.shipping,-88);
 assert.equal(estimatedGMVPayout(369.10,fees.merchant),238.72);
 assert.equal(estimatedMerchantFees({buyerPaidShippingFee:88}),undefined);
 assert.equal(estimatedGMVPayout(369.10,undefined),undefined);
});

test('GMV adds platform discounts and subtracts the seller shipping discount',()=>{
 const amounts={paid:'321.00',platformDiscount:'11.10',platformShippingDiscount:-59,sellerShippingDiscount:'8.25'};
 assert.equal(buyerPaymentGMV(amounts),382.85);
 assert.equal(buyerPaymentGMV({...amounts,platformDiscount:0,sellerShippingDiscount:0}),380);
 assert.equal(buyerPaymentGMV({...amounts,platformShippingDiscount:undefined}),undefined);
});

test('buyer payment uses saved CNY totals and converts available breakdowns',()=>{
 const values={paid:299,originalPrice:516.2,sellerDiscount:294.1,platformDiscount:11.1,shippingPaid:88,sellerShippingDiscount:0,platformShippingDiscount:-59};
 const amount={exchangeRate:'2.94571',CNYPayAmount:101.50,CNYProductAmount:175.24,incomeDetail:{CNYSellerDiscount:99.84}};
 assert.deepEqual(Object.values(buyerPaymentCNY(values,amount)),[101.5,175.24,99.84,3.77,29.87,0,-20.03]);
 assert.deepEqual(buyerPaymentCNY({paid:299,shippingPaid:undefined},{CNYPayAmount:101.50}),{paid:101.5,shippingPaid:undefined});
});

test('buyer payment preserves zero and leaves missing breakdown amounts empty',()=>{
 const amounts=buyerPaymentAmounts({payAmount:0,incomeDetail:{buyerPaidShippingFee:0,shippingFeePlatformDiscount:''}},{payAmount:'299.00'});
 assert.equal(amounts.paid,0);
 assert.equal(amounts.shippingPaid,0);
 assert.equal(amounts.platformShippingDiscount,undefined);
 assert.equal(buyerPaymentAmounts(undefined,{payAmount:'299.00'}).paid,'299.00');
 assert.equal(buyerPaymentAmounts({incomeDetail:{shippingFeePlatformDiscount:'59.00'}}).platformShippingDiscount,-59);
});

test('amount dialog uses authoritative profit and returns the ERP detail columns and signs',()=>{
 const view=orderAmountColumns({order:{currency:'MXN',site:'MX'},rate:{exchangeRate:'2.76873'},amount:{exchangeRate:'2.76873',payAmount:'273.28',CNYPayAmount:98.7,sellerDiscount:'344.09',CNYSellerDiscount:124.28,escrowAmount:'208.32',CNYEscrowAmount:75.24,purchasePrice:'108.26',CNYPurchasePrice:'39.10',orderProfit:'36.14',costProfitRatio:'92.43%',salesProfitRatio:'48.03%',incomeDetail:{originalTotalProductPrice:'598.19',platformDiscount:'50.82',buyerPaidShippingFee:70,originalShippingFee:'129',shippingFeePlatformDiscount:'59',estimatedCommissionFee:'-19.45',actualShippingFeeAmount:'-70',serviceAmount:'-20.33',estFeeTaxAmount:'-45.78'},costDetail:{}}});
 const find=label=>view.columns.flat().find(r=>r.label===label);
 assert.equal(find('商家承担的费用').original,-115.78);
 assert.equal(find('调整和其他').original,-6);
 assert.equal(find('TikTok运费折扣').original,-59);
 assert.equal(find('商家产品折扣').cny,124.28);
 assert.equal(find('采购金额').cny,'39.10');
 assert.equal(find('预估回款金额').cny,75.24);
 assert.equal(view.profit.cny,'36.14');
 assert.deepEqual(view.columns.map(c=>c[0].label),['买家支付的金额','商家承担的费用','预估回款金额']);
 assert.equal(view.costProfitRatio,'92.43%');
});

test('settled non-US bill retains settlement layout and platform amounts',()=>{
 const v=orderAmountColumns({order:{currency:'MXN',site:'MX',settled:true},rate:{exchangeRate:2},amount:{orderProfit:10,incomeDetail:{hasSettleAmount:true,revenueAmount:100,settlementAmount:80,subtotalBeforeDiscountAmount:120,sellerDiscountAmount:-20,subtotalAfterSellerDiscounts:100,actualSellerShippingCost:-10,estimatedCommissionFee:-10}}});
 assert.deepEqual(v.columns.map(c=>c[0].label),['总收入','总费用','回款金额']);
 assert.equal(v.columns[1][0].original,-20);assert.equal(v.columns[2][0].original,80);
 assert.equal(v.columns[1].find(r=>r.label==='其他费用').original,0);
});
