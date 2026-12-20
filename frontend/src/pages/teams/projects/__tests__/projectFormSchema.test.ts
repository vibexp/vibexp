import { projectFormSchema } from '../ProjectForm'

const valid = {
  name: 'App',
  slug: 'my-app-2',
  description: '',
  git_url: 'https://github.com/acme/app',
  homepage: '',
}

describe('projectFormSchema (create)', () => {
  const schema = projectFormSchema(true)

  it('accepts input the server accepts', () => {
    expect(schema.safeParse(valid).success).toBe(true)
  })

  it.each([
    ['a leading dash', '-app'],
    ['a double dash', 'my--app'],
    ['a trailing dash', 'app-'],
    ['upper case', 'App'],
    ['more than 100 characters', 'a'.repeat(101)],
  ])('rejects a slug with %s', (_label, slug) => {
    expect(schema.safeParse({ ...valid, slug }).success).toBe(false)
  })

  it('rejects a non-http(s) URL', () => {
    expect(
      schema.safeParse({ ...valid, git_url: 'ftp://example.com/repo' }).success
    ).toBe(false)
    expect(
      schema.safeParse({ ...valid, homepage: 'mailto:a@example.com' }).success
    ).toBe(false)
  })

  it('allows a description up to 1000 characters', () => {
    expect(
      schema.safeParse({ ...valid, description: 'x'.repeat(1000) }).success
    ).toBe(true)
    expect(
      schema.safeParse({ ...valid, description: 'x'.repeat(1001) }).success
    ).toBe(false)
  })
})

describe('projectFormSchema (edit)', () => {
  it('keeps a legacy slug editable', () => {
    const schema = projectFormSchema(false)
    expect(schema.safeParse({ ...valid, slug: 'legacy--slug-' }).success).toBe(
      true
    )
  })
})
