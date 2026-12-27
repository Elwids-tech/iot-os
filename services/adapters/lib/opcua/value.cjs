// What a node-opcua Variant holds, as browsing shows it and collecting stores it.
const { DataType, VariantArrayType } = require("node-opcua-client");

/**
 * node-opcua gives a 64-bit integer as its two unsigned halves, [high, low]; here it is a
 * number, a list or matrix of them a list of numbers. Past 2^53 a number is the nearest
 * one a double holds, as every other number the platform keeps. Other values are as they are.
 */
function plain(variant) {
  const value = variant?.value ?? null;
  const signed = variant?.dataType === DataType.Int64;
  if (value === null || !(signed || variant.dataType === DataType.UInt64)) return value;
  const whole = ([high, low]) => (signed ? high | 0 : high) * 2 ** 32 + low;
  return variant.arrayType === VariantArrayType.Scalar ? whole(value) : Array.from(value, whole);
}

module.exports = { plain };
