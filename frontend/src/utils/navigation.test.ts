import { staysInDocument } from './navigation'

const HERE = 'https://app.example.com/memories/m1?tab=a#intro'

describe('staysInDocument', () => {
  it.each([
    ['/memories/m1?tab=a#intro', true],
    ['/memories/m1?tab=a#other', true],
    // Without a fragment the browser loads the page, even the current one.
    ['/memories/m1?tab=a', false],
    ['/memories/m1#intro', false],
    ['/memories/m2?tab=a#intro', false],
    ['https://other.example.com/memories/m1?tab=a#intro', false],
  ])('%s: %s', (url, expected) => {
    expect(staysInDocument(url, HERE)).toBe(expected)
  })
})
