import { describe, expect, it } from 'vitest'
import { bytesToMb, formatGB, formatHours, mbToBytes } from './format'

describe('format', () => {
  it('formats seconds as h:mm', () => {
    expect(formatHours(0)).toBe('0:00')
    expect(formatHours(3660)).toBe('1:01')
    expect(formatHours(90000)).toBe('25:00')
  })
  it('formats bytes as binary GB with two decimals', () => {
    expect(formatGB(0)).toBe('0.00')
    expect(formatGB(1610612736)).toBe('1.50')
  })
  it('converts between MB and bytes', () => {
    expect(mbToBytes(0.5)).toBe(524288)
    expect(mbToBytes(2.5)).toBe(2621440)
    expect(bytesToMb(1048576)).toBe(1)
  })
  it('shows a saved threshold as the MB value the user typed', () => {
    expect(bytesToMb(mbToBytes(0.1))).toBe(0.1)
    expect(bytesToMb(mbToBytes(1.3))).toBe(1.3)
    expect(bytesToMb(mbToBytes(0.7))).toBe(0.7)
  })
})
