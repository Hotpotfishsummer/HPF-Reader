import { beforeEach, describe, expect, it } from 'vitest'
import {
  buildHeatmapCells,
  computeReadingSummary,
  formatDurationCompact,
  formatLocalDateKey,
  loadReadingStats,
  recordReadingDuration,
} from '../readingStatsStore'

describe('readingStatsStore', () => {
  beforeEach(() => {
    localStorage.clear()
  })

  it('records daily and per-book durations', () => {
    const day = new Date(2026, 11, 13, 21, 0, 0)
    recordReadingDuration('book-a', 300, day)
    recordReadingDuration('book-a', 120, day)
    recordReadingDuration('book-b', 600, day)

    const stats = loadReadingStats()
    const key = formatLocalDateKey(day)
    expect(stats.dailySeconds[key]).toBe(1020)
    expect(stats.bookSeconds['book-a']).toBe(420)
    expect(stats.bookSeconds['book-b']).toBe(600)
  })

  it('computes streak, week total, and heatmap levels', () => {
    const today = new Date(2026, 11, 13, 12, 0, 0)
    const yesterday = new Date(2026, 11, 12, 12, 0, 0)
    const twoDaysAgo = new Date(2026, 11, 11, 12, 0, 0)

    recordReadingDuration('book-a', 1800, twoDaysAgo)
    recordReadingDuration('book-a', 900, yesterday)
    recordReadingDuration('book-a', 3700, today)

    const stats = loadReadingStats()
    const summary = computeReadingSummary(stats, today)
    expect(summary.todaySeconds).toBe(3700)
    expect(summary.weekSeconds).toBe(6400)
    expect(summary.totalSeconds).toBe(6400)
    expect(summary.streakDays).toBe(3)
    expect(summary.activeDays).toBe(3)

    const cells = buildHeatmapCells(stats, 2, today)
    expect(cells).toHaveLength(14)
    expect(cells[cells.length - 1]?.level).toBe(4)
    expect(cells[cells.length - 2]?.level).toBe(2)
    expect(cells[cells.length - 3]?.level).toBe(3)
  })

  it('formats durations compactly', () => {
    expect(formatDurationCompact(45)).toBe('45s')
    expect(formatDurationCompact(600)).toBe('10m')
    expect(formatDurationCompact(3600)).toBe('1h')
    expect(formatDurationCompact(5400)).toBe('1h 30m')
  })
})
