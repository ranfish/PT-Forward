/**
 * useUnitFactor §59.753: 尺寸/速度单位选择与换算的单源基建。
 *
 * 收编三页面的同型实现〔§59.43 铁律「机制优先于记忆」〕：
 * - SeedingRuleList: 本地 sizeUnits/speedUnits + displayValueForField
 * - FilterRuleList: 1048576/1073741824 魔数换算〔size MB/GB 二档〕
 * - SubscriptionDetail: 同 FilterRuleList 同型魔数
 *
 * UI 基建：条件表单/限速输入的「input-number + a-select 单位选择」共用
 * 单位表（v-for :options）+ factor 换算 + 字节智能选档。
 */

export interface UnitFactor {
  value: string
  factor: number
}

/** 尺寸单位（三档——MB/GB/TB）。 */
export const sizeUnits: UnitFactor[] = [
  { value: 'MB', factor: 1024 * 1024 },
  { value: 'GB', factor: 1024 * 1024 * 1024 },
  { value: 'TB', factor: 1024 * 1024 * 1024 * 1024 },
]

/** 速度单位（KB/s/MB/s）。 */
export const speedUnits: UnitFactor[] = [
  { value: 'KB/s', factor: 1024 },
  { value: 'MB/s', factor: 1024 * 1024 },
]

/**
 * bytesToSizeInput 字节 → { 表单值, 单位 }（智能选档：最大能整除显示
 * 的档位；0/未知 → GB 档 0——原 FilterRuleList 语义兼容）。
 */
export function bytesToSizeInput(bytes: number): { value: number; unit: string } {
  const b = Number(bytes) || 0
  if (b === 0) return { value: 0, unit: 'GB' }
  // 从最大档往下找第一个 ≥1 的档（值保留两位小数）。
  for (let i = sizeUnits.length - 1; i > 0; i--) {
    const v = b / sizeUnits[i].factor
    if (v >= 1) return { value: Math.round(v * 100) / 100, unit: sizeUnits[i].value }
  }
  return { value: Math.round((b / sizeUnits[0].factor) * 100) / 100, unit: sizeUnits[0].value }
}

/** sizeInputToBytes 表单值 × 单位 factor → 字节。 */
export function sizeInputToBytes(value: number, unit: string): number {
  const u = sizeUnits.find(x => x.value === unit) || sizeUnits[1]
  return Math.round((Number(value) || 0) * u.factor)
}

/**
 * bytesToSpeedInput 字节/秒 → { 表单值, 单位索引 }（<1MB 用 KB 精确显示）。
 */
export function bytesToSpeedInput(bytes: number): { value: number; unitIdx: number } {
  const b = Number(bytes) || 0
  if (b > 0 && b < speedUnits[1].factor) {
    return { value: Math.round((b / speedUnits[0].factor) * 100) / 100, unitIdx: 0 }
  }
  return { value: Math.round((b / speedUnits[1].factor) * 100) / 100, unitIdx: 1 }
}

/** speedInputToBytes 表单值 × 单位 factor → 字节/秒。 */
export function speedInputToBytes(value: number, unitIdx: number): number {
  const u = speedUnits[unitIdx] || speedUnits[1]
  return Math.round((Number(value) || 0) * u.factor)
}
