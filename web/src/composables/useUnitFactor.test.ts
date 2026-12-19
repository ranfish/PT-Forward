import { describe, expect, it } from 'vitest'
import {
  bytesToSizeInput,
  bytesToSpeedInput,
  sizeInputToBytes,
  sizeUnits,
  speedInputToBytes,
  speedUnits,
} from './useUnitFactor'

describe('useUnitFactor §59.753', () => {
  describe('单位表', () => {
    it('sizeUnits 三档 MB/GB/TB', () => {
      expect(sizeUnits.map(u => u.value)).toEqual(['MB', 'GB', 'TB'])
      expect(sizeUnits[0].factor).toBe(1048576)
      expect(sizeUnits[1].factor).toBe(1073741824)
    })
    it('speedUnits 双档 KB/s MB/s', () => {
      expect(speedUnits.map(u => u.value)).toEqual(['KB/s', 'MB/s'])
      expect(speedUnits[0].factor).toBe(1024)
    })
  })

  describe('bytesToSizeInput 智能选档', () => {
    it('0 → GB 档 0（原语义兼容）', () => {
      expect(bytesToSizeInput(0)).toEqual({ value: 0, unit: 'GB' })
    })
    it('512000 字节 → 0.49 MB', () => {
      const r = bytesToSizeInput(512000)
      expect(r.unit).toBe('MB')
      expect(Math.abs(r.value - 0.49)).toBeLessThan(0.01)
    })
    it('2GB → GB 档', () => {
      const r = bytesToSizeInput(2 * 1073741824)
      expect(r.unit).toBe('GB')
      expect(r.value).toBe(2)
    })
    it('3TB → TB 档', () => {
      const r = bytesToSizeInput(3 * 1024 ** 4)
      expect(r.unit).toBe('TB')
      expect(r.value).toBe(3)
    })
  })

  describe('sizeInputToBytes 往返', () => {
    it('5 GB → 5368709120', () => {
      expect(sizeInputToBytes(5, 'GB')).toBe(5368709120)
    })
    it('往返无损', () => {
      const bytes = 3 * 1024 ** 4
      const { value, unit } = bytesToSizeInput(bytes)
      expect(sizeInputToBytes(value, unit)).toBe(bytes)
    })
    it('未知单位回落 GB', () => {
      expect(sizeInputToBytes(1, 'XX')).toBe(1073741824)
    })
  })

  describe('bytesToSpeedInput 智能选档', () => {
    it('512000 → 500 KB/s（<1MB 用 KB 精确）', () => {
      const r = bytesToSpeedInput(512000)
      expect(r.unitIdx).toBe(0)
      expect(r.value).toBe(500)
    })
    it('0 → MB 档 0', () => {
      expect(bytesToSpeedInput(0)).toEqual({ value: 0, unitIdx: 1 })
    })
    it('2MB → MB 档', () => {
      expect(bytesToSpeedInput(2 * 1048576)).toEqual({ value: 2, unitIdx: 1 })
    })
  })

  describe('speedInputToBytes 往返', () => {
    it('500 KB/s → 512000', () => {
      expect(speedInputToBytes(500, 0)).toBe(512000)
    })
    it('往返无损', () => {
      const r = bytesToSpeedInput(512000)
      expect(speedInputToBytes(r.value, r.unitIdx)).toBe(512000)
    })
  })
})
