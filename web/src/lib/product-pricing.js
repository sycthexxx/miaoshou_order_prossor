const revenueRate = 0.86;
const buyerFreightFeeRate = 0.06;
export const buyerPaymentRate = 0.25110;
export const buyerPaymentOffset = 28.38465;
const unitFee = 6;

export function estimatePricing({productCost, firstMile, exchange, margin, weight, freightRate, buyerFreight, freightRelief}) {
 const inputs = [productCost, firstMile, exchange, margin, weight, freightRate, buyerFreight, freightRelief];
 if (inputs.some(value => !Number.isFinite(value) || value < 0) || exchange <= 0 || weight <= 0 || margin >= 100) {
  return {error:'请填写有效的成本、汇率、重量和利润率。利润率须低于 100%。'};
 }

 const cost = (productCost + firstMile) * exchange;
 const freight = Math.round(weight * freightRate * 100) / 100;
 const merchantFreight = buyerFreight + freightRelief - freight;
 const fixed = merchantFreight - buyerFreightFeeRate * buyerFreight - unitFee;
 const slope = revenueRate - margin / 100;
 const offset = fixed - cost;
 const noPrice = {error:'当前成本和利润率组合没有可行售价。'};
 const centsAtLeast = price => Math.ceil(price * 100 - 1e-8);
 const rawTax = buyerPaid => buyerPaymentRate * buyerPaid - buyerPaymentOffset;
 const taxAt = cents => Math.max(0, Math.round(rawTax(cents / 100 + buyerFreight)));

 let cents = 1;
 if (slope > 0) {
  // The rounded tax is at least the unrounded tax minus 0.50 MXN.
  cents = Math.max(cents, centsAtLeast(-offset / slope));
  const netSlope = slope - buyerPaymentRate;
  if (netSlope > 1e-12) {
   cents = Math.max(cents, centsAtLeast((buyerPaymentRate * buyerFreight - buyerPaymentOffset - 0.5 - offset) / netSlope));
  }
 }
 // After the zero-tax band, the cent-aligned tax bands repeat every 2,511 MXN of tax.
 // Over a repeat, the available profit at the same position changes by a constant.
 let deduction;
 for (let band = 0; band <= 2511; band++) {
  if (!Number.isSafeInteger(cents)) return noPrice;
  deduction = taxAt(cents);
  if (slope * cents / 100 + offset >= deduction - 1e-9) break;
  if (slope <= 0 || band === 2511) return noPrice;

  const required = Math.max(cents + 1, centsAtLeast((deduction - offset) / slope));
  if (taxAt(required) === deduction) {
   cents = required;
   break;
  }
  const nextBandStart = ((deduction + 0.5 + buyerPaymentOffset) / buyerPaymentRate - buyerFreight) * 100;
  const wholeCents = Math.floor(nextBandStart);
  cents = Math.max(cents + 1, wholeCents + (taxAt(wholeCents) === deduction ? 1 : 0));
 }
 if (!Number.isSafeInteger(cents)) return noPrice;
 const price = cents / 100;
 const buyerPaid = price + buyerFreight;
 deduction = taxAt(cents);
 const payout = revenueRate * price + fixed - deduction;
 const profit = payout - cost;
 return {price, cost, freight, merchantFreight, buyerFreight, buyerPaid, rawIVA:rawTax(buyerPaid), deduction, payout, profit, margin:profit / price * 100};
}
