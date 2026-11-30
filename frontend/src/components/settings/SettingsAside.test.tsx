/**
 * @vitest-environment jsdom
 */
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'

import { SettingsAside } from './SettingsLayout'

/*
 * The source beside a value is a word for the eye and a sentence on hover. A
 * title is read by a pointer only, so the sentence is also on the page for a
 * screen reader, and the word is not read twice.
 */

afterEach(cleanup)

describe('SettingsAside', () => {
  it('reads the source as a sentence, not only as a title', () => {
    render(<SettingsAside label="Session lifetime" value="24 hours" source="environment" />)

    const word = screen.getByText('from env')
    expect(word.getAttribute('aria-hidden')).toBe('true')
    expect(word.getAttribute('title')).toMatch(/environment at boot/)

    const sentence = screen.getByText(/environment at boot/)
    expect(sentence.className).toContain('sr-only')
  })

  it('says nothing about a source it was not given', () => {
    render(<SettingsAside label="Session lifetime" value="24 hours" />)
    expect(screen.queryByText('from env')).toBeNull()
    expect(screen.queryByText(/at boot/)).toBeNull()
  })
})
