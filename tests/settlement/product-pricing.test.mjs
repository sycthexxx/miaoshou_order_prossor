import test from 'node:test';
import assert from 'node:assert/strict';
import {estimatePricing} from '../../web/src/lib/product-pricing.js';

const inputs = {productCost:35, firstMile:8, exchange:2.8, margin:20,
 weight:450, freightRate:0.31, buyerFreight:75, freightRelief:39};

function differenceAt(price, input) {
 const totalFreight = Math.round(input.weight * input.freightRate * 100) / 100;
 const merchantFreight = input.buyerFreight + input.freightRelief - totalFreight;
 const payout = 0.86 * price + merchantFreight - 0.06 * input.buyerFreight - 6
  - Math.max(0, Math.round(0.25110 * (price + input.buyerFreight) - 28.38465));
 return payout - (input.productCost + input.firstMile) * input.exchange - price * input.margin / 100;
}

test('prices to the lowest passing cent on both branches of the payout deduction', () => {
 for (const input of [inputs,
  {...inputs, productCost:1, firstMile:0, buyerFreight:0, freightRelief:0, weight:20},
  {...inputs, productCost:9, firstMile:0, buyerFreight:40, freightRelief:0, weight:30, margin:75}
 ]) {
  const result = estimatePricing(input);
  assert.ok(!result.error);
  assert.ok(differenceAt(result.price, input) >= -1e-9);
  const resultCents = Math.round(result.price * 100);
  for (let cents = 1; cents < resultCents; cents++) {
   assert.ok(differenceAt(cents / 100, input) < -1e-9);
  }
  assert.ok(result.margin >= input.margin - 1e-9);
 }
});

test('handles invalid parameters and an unattainable profit margin', () => {
 assert.ok(estimatePricing({...inputs, weight:0}).error);
 assert.ok(estimatePricing({...inputs, exchange:0}).error);
 assert.ok(estimatePricing({...inputs, margin:70}).error);
});
