import type { MCPTool } from '../mcp-tools'
import { mcpTools } from '../mcp-tools'
import { getToolKind, getToolSummary, groupTools } from '../tool-groups'

function makeTool(name: string, description = 'Does a thing.'): MCPTool {
  return {
    name,
    description,
    inputSchema: {
      type: 'object',
      properties: {},
      required: [],
      additionalProperties: false,
    },
  }
}

describe('getToolKind', () => {
  it('classifies create/update/post/reply tools as writes', () => {
    expect(getToolKind(makeTool('vibexp_io_create_artifact'))).toBe('write')
    expect(getToolKind(makeTool('vibexp_io_update_memory'))).toBe('write')
    expect(getToolKind(makeTool('vibexp_io_post_to_feed'))).toBe('write')
    expect(getToolKind(makeTool('vibexp_io_reply_to_feed_item'))).toBe('write')
    expect(getToolKind(makeTool('vibexp_io_link_resources'))).toBe('write')
    expect(getToolKind(makeTool('vibexp_io_create_project'))).toBe('write')
  })

  it('classifies the blueprint, prompt and attachment mutations as writes', () => {
    expect(getToolKind(makeTool('vibexp_io_create_blueprint'))).toBe('write')
    expect(getToolKind(makeTool('vibexp_io_update_blueprint'))).toBe('write')
    expect(getToolKind(makeTool('vibexp_io_create_prompt'))).toBe('write')
    expect(getToolKind(makeTool('vibexp_io_update_prompt'))).toBe('write')
    expect(getToolKind(makeTool('vibexp_io_upload_attachment'))).toBe('write')
    expect(getToolKind(makeTool('vibexp_io_delete_attachment'))).toBe('write')
    expect(getToolKind(makeTool('vibexp_io_delete_resource'))).toBe('write')
    expect(getToolKind(makeTool('vibexp_io_lock_resource'))).toBe('write')
  })

  it('classifies render_prompt and list_attachments as reads', () => {
    // Both sit in a domain whose other tools mutate, so the allow-list is what
    // keeps them labelled correctly -- a name heuristic over the domain would
    // not.
    expect(getToolKind(makeTool('vibexp_io_render_prompt'))).toBe('read')
    expect(getToolKind(makeTool('vibexp_io_list_attachments'))).toBe('read')
  })

  it('classifies search/get/list tools as reads', () => {
    expect(getToolKind(makeTool('vibexp_io_get_resource'))).toBe('read')
    expect(getToolKind(makeTool('vibexp_io_list_resources'))).toBe('read')
    expect(getToolKind(makeTool('vibexp_io_list_teams'))).toBe('read')
    expect(getToolKind(makeTool('vibexp_io_list_teams_and_projects'))).toBe(
      'read'
    )
  })
})

describe('getToolSummary', () => {
  it('returns the first sentence of the description', () => {
    expect(
      getToolSummary(makeTool('x', 'Create a new artifact. More detail here.'))
    ).toBe('Create a new artifact.')
  })

  it('truncates a long description with no early sentence break', () => {
    const long = 'a'.repeat(200)
    const summary = getToolSummary(makeTool('x', long))
    expect(summary.endsWith('…')).toBe(true)
    expect(summary.length).toBeLessThan(long.length)
  })
})

describe('groupTools', () => {
  it('buckets tools into ordered, labelled groups', () => {
    const groups = groupTools(mcpTools)
    expect(groups.map(g => g.id)).toEqual([
      'artifacts',
      'memories',
      'blueprints',
      'prompts',
      'resources',
      'attachments',
      'projects-feeds',
      'teams',
      'account',
    ])
  })

  it('places every tool in exactly one group', () => {
    const groups = groupTools(mcpTools)
    const grouped = groups.flatMap(g => g.tools)
    expect(grouped).toHaveLength(mcpTools.length)
    expect(new Set(grouped.map(t => t.name)).size).toBe(mcpTools.length)
  })

  it('routes artifact and memory tools to their dedicated groups', () => {
    const groups = groupTools(mcpTools)
    const artifacts = groups.find(g => g.id === 'artifacts')
    const memories = groups.find(g => g.id === 'memories')
    expect(artifacts?.tools.every(t => t.name.includes('_artifact'))).toBe(true)
    expect(memories?.tools.every(t => t.name.includes('_memor'))).toBe(true)
  })

  it('routes the link_resources write tool to the resources group', () => {
    const groups = groupTools(mcpTools)
    const resources = groups.find(g => g.id === 'resources')
    const names = resources?.tools.map(t => t.name) ?? []
    expect(names).toContain('vibexp_io_link_resources')
    // It must not be claimed by an earlier group.
    expect(groups.find(g => g.id === 'artifacts')?.tools).not.toContain(
      'vibexp_io_link_resources'
    )
  })

  it('gives the blueprint, prompt and attachment tools named groups', () => {
    // Without a dedicated GROUP_DEF each of these falls through to the
    // "Account & Search" catch-all, which is exactly the drift #939 fixed.
    const groups = groupTools(mcpTools)
    const idOf = (name: string) =>
      groups.find(g => g.tools.some(t => t.name === name))?.id

    expect(idOf('vibexp_io_create_blueprint')).toBe('blueprints')
    expect(idOf('vibexp_io_update_blueprint')).toBe('blueprints')
    expect(idOf('vibexp_io_create_prompt')).toBe('prompts')
    expect(idOf('vibexp_io_render_prompt')).toBe('prompts')
    expect(idOf('vibexp_io_upload_attachment')).toBe('attachments')
    expect(idOf('vibexp_io_delete_attachment')).toBe('attachments')
    expect(idOf('vibexp_io_delete_resource')).toBe('resources')
    expect(idOf('vibexp_io_lock_resource')).toBe('resources')
    // No `_resource` in its name: matched explicitly, or it would fall through
    // to the catch-all (#1268).
    expect(idOf('vibexp_io_list_statuses')).toBe('resources')

    const account = groups.find(g => g.id === 'account')
    expect(account?.tools.map(t => t.name)).toEqual([
      'vibexp_io_get_user',
      'vibexp_io_search',
    ])
  })

  it('leads the Resources group with the two primary read tools', () => {
    // Groups render in mcpTools order and nothing sorts them, so the order the
    // modules are spread in IS the page's reading order. Pinned because it is
    // otherwise incidental: moving `...resourceTools` after `...metadataTools`
    // silently promotes the niche list_resource_metadata above get/list
    // (caught in review on #939).
    const resources = groupTools(mcpTools).find(g => g.id === 'resources')
    expect(resources?.tools.map(t => t.name)).toEqual([
      'vibexp_io_get_resource',
      'vibexp_io_list_resources',
      'vibexp_io_delete_resource',
      'vibexp_io_lock_resource',
      'vibexp_io_list_statuses',
      'vibexp_io_list_resource_metadata',
      'vibexp_io_link_resources',
    ])
  })

  it('files the create project tool under Projects & Feeds', () => {
    const groups = groupTools(mcpTools)
    const projectsFeeds = groups.find(g => g.id === 'projects-feeds')
    expect(projectsFeeds?.tools.map(t => t.name)).toContain(
      'vibexp_io_create_project'
    )
  })

  it('omits groups with no matching tools', () => {
    const groups = groupTools([makeTool('vibexp_io_list_teams')])
    expect(groups.map(g => g.id)).toEqual(['teams'])
  })

  it('files the merged discovery tool under Projects & Feeds', () => {
    // vibexp_io_list_teams_and_projects matches BOTH the projects-feeds rule
    // (`_project`) and the teams rule (`_team`), and groups are first-match-wins
    // in declaration order — so it lands in projects-feeds. Pinned here because
    // it is otherwise incidental: reordering the group list would silently move
    // this tool, and the assertion is what would catch it (#815).
    const groups = groupTools([makeTool('vibexp_io_list_teams_and_projects')])
    expect(groups.map(g => g.id)).toEqual(['projects-feeds'])
  })

  it('drops tools filtered out before grouping', () => {
    const groups = groupTools([])
    expect(groups).toHaveLength(0)
  })
})
