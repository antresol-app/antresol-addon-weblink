// The pre-filter before the server is asked about a text.
import { describe, expect, it } from 'vitest'
import { looksLikeLink } from '../link'

describe('looksLikeLink', () => {
  it('passes a text that may hold a video link', () => {
    for (const text of ['youtu.be/abcdefghijk', 'https://m.youtube.com/watch?v=abcdefghijk', 'WWW.YouTube.com/shorts/abcdefghijk'])
      expect(looksLikeLink(text), text).toBe(true)
  })
  it('holds back a plain search', () => {
    for (const text of ['youtube', 'interstellar', '', 'youtube.company']) expect(looksLikeLink(text), text).toBe(false)
  })
})
