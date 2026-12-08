import { describe, expect, it } from 'vitest'
import { teamGroupSlug, validTeamGroupName } from './teamGroup'

describe('teamGroupSlug', () => {
  it('proposes a Kubernetes name from a free display name', () => {
    expect(teamGroupSlug('Platform Team')).toBe('platform-team')
    expect(teamGroupSlug('SRE')).toBe('sre')
    expect(teamGroupSlug('  Payments / EU ')).toBe('payments-eu')
    expect(teamGroupSlug('a--b__c')).toBe('a-b-c')
    expect(teamGroupSlug('-already-a-slug-')).toBe('already-a-slug')
  })

  it('has nothing to propose when nothing is left', () => {
    expect(teamGroupSlug('!!!')).toBe('')
    expect(teamGroupSlug('')).toBe('')
  })

  it('cuts to a label without leaving a trailing dash', () => {
    expect(teamGroupSlug('a'.repeat(70))).toBe('a'.repeat(63))
    expect(teamGroupSlug(`${'a'.repeat(62)} b`)).toBe('a'.repeat(62))
  })

  it('only ever proposes a valid name', () => {
    for (const display of ['Platform Team', 'SRE', 'Team 42', 'x'.repeat(100)]) {
      expect(validTeamGroupName(teamGroupSlug(display))).toBe(true)
    }
  })
})

describe('validTeamGroupName', () => {
  it('holds the rule the server holds', () => {
    for (const good of ['a', 'payments', 'platform-eng', 'team-1', 'a'.repeat(63)]) {
      expect(validTeamGroupName(good)).toBe(true)
    }
    for (const bad of ['', 'Payments', 'a b', 'a:b', '-edge', 'edge-', 'a.b', 'a_b', 'a'.repeat(64)]) {
      expect(validTeamGroupName(bad)).toBe(false)
    }
  })
})
