/**
 * Switching organization remounts `OrganizationScope` and calls
 * `forgetOrganizationData`. Data of a team that is held anywhere else survives
 * the switch, so every place that could hold some is listed here. When this
 * fails, decide where the new context or module-level variable belongs before
 * adding it to a list.
 */
const sources = import.meta.glob<string>(
  ['/src/**/*.{ts,tsx}', '!/src/**/*.test.{ts,tsx}', '!/src/**/__tests__/**'],
  { query: '?raw', import: 'default', eager: true }
)

function filesMatching(pattern: RegExp): string[] {
  return Object.entries(sources)
    .filter(([, source]) => pattern.test(source))
    .map(([path]) => path.replace('/src/', ''))
    .sort()
}

/** Hold no team data, so they may be mounted anywhere. */
const CONTEXTS_WITHOUT_TEAM_DATA = [
  'components/patterns/reading-page/readingChrome.tsx',
  'components/ui/form.tsx',
  'components/ui/panel.tsx',
  'contexts/AlertContext.tsx',
  'contexts/AuthContext.tsx',
  'contexts/OrganizationContext.tsx',
  'features/site-info/SiteInfoContext.ts',
  'lib/theme.tsx',
]

/** Hold team or project data; mounted by, or inside, `OrganizationScope`. */
const CONTEXTS_WITH_TEAM_DATA = [
  'components/layout/ShellContext.tsx',
  'contexts/ProjectContext.tsx',
  'contexts/TeamContext.tsx',
]

/** Module-level state that `forgetOrganizationData` resets. */
const RESET_STORES = [
  'hooks/statusCatalogStore.ts',
  'pages/search/searchSummaryStore.ts',
]

/** Module-level state without team data. */
const OTHER_MODULE_STATE = [
  'components/mermaidTheme.ts', // a canvas for measuring colors
  'features/onboarding/autoOpen.ts', // the user the onboarding opened for
  'features/onboarding/progress.ts', // onboarding steps by user
  'lib/teamForbidden.ts', // listeners
]

it('every context is known to hold team data or not to', () => {
  expect(filesMatching(/\bcreateContext\b\s*[<(]/)).toEqual(
    [...CONTEXTS_WITHOUT_TEAM_DATA, ...CONTEXTS_WITH_TEAM_DATA].sort()
  )
})

it('every module-level store is reset or holds no team data', () => {
  // At the top of a module: a `let`, an empty Map or Set to be filled later, or
  // an empty list or object that is not named like a constant.
  const state =
    /^(export )?(let \w|const \w+[^=\n]*=\s*new (Map|Set|WeakMap)(<.*>)?\(\)|const [a-z]\w*[^=\n]*=\s*(\[\]|\{\})$)/m
  expect(filesMatching(state)).toEqual(
    [...RESET_STORES, ...OTHER_MODULE_STATE].sort()
  )
})

it('the app mounts team data only inside OrganizationScope', () => {
  expect(filesMatching(/<(TeamProvider|ProjectProvider)\b/)).toEqual([
    'features/organization-scope/OrganizationScope.tsx',
  ])
  expect(sources['/src/App.tsx']).toMatch(
    /<OrganizationScope>[\s\S]*<Layout>[\s\S]*<\/OrganizationScope>/
  )
  expect(filesMatching(/<ShellProvider\b/)).toEqual([
    'components/layout/Layout.tsx',
  ])
})
