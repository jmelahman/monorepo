import { defineConfig } from 'vitepress'
import llmstxt from 'vitepress-plugin-llms'

export default defineConfig({
  vite: {
    plugins: [llmstxt()],
  },
  transformHead({ pageData, siteData }) {
    if (pageData.frontmatter.layout === 'home') return []
    return [
      ['link', {
        rel: 'alternate',
        type: 'text/markdown',
        href: `${siteData.base}${pageData.relativePath}`,
      }],
    ]
  },
  title: 'Agentic Kanban',
  description: 'A kanban board for managing AI agent sessions.',
  base: '/agentic-kanban/',
  lastUpdated: true,
  cleanUrls: true,
  ignoreDeadLinks: 'localhostLinks',
  head: [
    ['link', { rel: 'icon', type: 'image/svg+xml', href: '/agentic-kanban/favicon.svg' }],
    ['meta', { name: 'theme-color', content: '#ef4444' }],
  ],
  themeConfig: {
    logo: '/favicon.svg',
    nav: [
      { text: 'Guide', link: '/guide/', activeMatch: '/guide/' },
      { text: 'Reference', link: '/reference/api', activeMatch: '/reference/' },
      { text: 'Releases', link: 'https://github.com/jmelahman/agentic-kanban/releases' },
    ],
    sidebar: {
      '/guide/': [
        {
          text: 'Guide',
          items: [
            { text: 'Introduction', link: '/guide/' },
            { text: 'Install', link: '/guide/install' },
            { text: 'Quickstart', link: '/guide/quickstart' },
            { text: 'Configuration', link: '/guide/configuration' },
            { text: 'Worker toolchain', link: '/guide/workers' },
            { text: 'Overview', link: '/guide/overview' },
            { text: 'Creating and archiving tickets', link: '/guide/studio-tickets' },
            { text: 'Progress', link: '/guide/progress' },
            { text: 'Command palette', link: '/guide/board-search' },
            { text: 'Director', link: '/guide/director' },
            { text: 'Staff agents', link: '/guide/staff-agents' },
            { text: 'OpenCode workers', link: '/guide/opencode' },
            { text: 'Codex workers', link: '/guide/codex' },
            { text: 'Prompt eval suite', link: '/guide/eval-suite' },
            { text: 'Header usage', link: '/guide/usage' },
            { text: 'Board files', link: '/guide/board-files' },
            { text: 'Monorepos', link: '/guide/monorepos' },
            { text: 'Disk space', link: '/guide/disk' },
            { text: 'Mobile', link: '/guide/mobile' },
            { text: 'Desktop app', link: '/guide/desktop' },
            { text: 'Linux reports', link: '/guide/linux-reports' },
            { text: 'Insights KPIs', link: '/guide/insights-kpis' },
            { text: 'Worker models and Insights', link: '/guide/model-insights' },
            { text: 'API versions', link: '/guide/api-versions' },
          ],
        },
      ],
      '/reference/': [
        {
          text: 'Reference',
          items: [
            { text: 'REST API', link: '/reference/api' },
            { text: 'CLI', link: '/reference/cli' },
          ],
        },
      ],
    },
    socialLinks: [
      { icon: 'github', link: 'https://github.com/jmelahman/agentic-kanban' },
    ],
    editLink: {
      pattern: 'https://github.com/jmelahman/agentic-kanban/edit/master/docs/:path',
      text: 'Edit this page on GitHub',
    },
    search: { provider: 'local' },
    footer: {
      message: '<a href="https://jamison.lahman.dev/">Jamison Lahman</a>',
    },
  },
})
