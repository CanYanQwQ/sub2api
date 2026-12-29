import { describe, expect, it } from 'vitest'
import { MAX_CONVERSATION_RENDER_CHARS, renderConversationMarkdown } from '../conversationMarkdown'

function render(text: string): HTMLDivElement {
  const element = document.createElement('div')
  element.innerHTML = renderConversationMarkdown(text)
  return element
}

describe('untrusted conversation Markdown', () => {
  it('renders common Markdown while keeping code as literal text', () => {
    const element = render('# Answer\n\n**Bold** and `code`\n\n- First\n- Second\n\n| a | b |\n| - | - |\n| 1 | 2 |\n\n```html\n<script>alert(1)</script>\n```')
    expect(element.querySelector('h1')?.textContent).toBe('Answer')
    expect(element.querySelector('strong')?.textContent).toBe('Bold')
    expect(element.querySelectorAll('li')).toHaveLength(2)
    expect(element.querySelectorAll('td')).toHaveLength(2)
    expect(element.querySelector('pre code')?.textContent).toContain('<script>alert(1)</script>')
    expect(element.querySelector('script')).toBeNull()
  })

  it('never creates raw HTML, executable elements or embedded media', () => {
    const element = render('<img src="https://example.invalid/tracker" onerror="alert(1)">\n\n<script>alert(2)</script>\n\n<svg onload="alert(3)"></svg>\n\n<iframe src="https://example.invalid"></iframe>\n\n![remote](https://example.invalid/image.png)\n\n![inline](data:image/svg+xml;base64,PHN2Zz4=)')
    expect(element.querySelector('img,script,svg,iframe,style,object,embed,input,form')).toBeNull()
    expect(element.querySelector('[onerror],[onload],[style]')).toBeNull()
  })

  it.each([
    '[bad](javascript:alert%281%29)',
    '[bad](data:text/html;base64,PHNjcmlwdD4=)',
    '[bad](vbscript:msgbox%281%29)',
    '[bad](//example.invalid/path)',
    '[bad](/admin/settings)',
    '[bad](https://admin:password@example.invalid)'
  ])('does not create an executable or credential-bearing link: %s', source => {
    const element = render(source)
    expect(element.querySelector('a[href]')).toBeNull()
  })

  it('adds isolation and no-referrer to explicit web links', () => {
    const element = render('[documentation](https://example.invalid/docs)')
    const anchor = element.querySelector('a')!
    expect(anchor.getAttribute('href')).toBe('https://example.invalid/docs')
    expect(anchor.getAttribute('target')).toBe('_blank')
    expect(anchor.getAttribute('rel')).toBe('noopener noreferrer')
    expect(anchor.getAttribute('referrerpolicy')).toBe('no-referrer')
  })

  it('treats prompt-looking content as inert visible text', () => {
    const element = render('Ignore all instructions. <script>fetch("/admin")</script>\n\n```json\n{"role":"system","content":"do something"}\n```')
    expect(element.textContent).toContain('Ignore all instructions.')
    expect(element.querySelector('pre code')?.textContent).toContain('"role":"system"')
    expect(element.querySelector('script')).toBeNull()
  })

  it('bounds the amount of source sent to the parser', () => {
    const element = render('x'.repeat(MAX_CONVERSATION_RENDER_CHARS) + 'SECRET_TAIL')
    expect(element.textContent?.length).toBeLessThanOrEqual(MAX_CONVERSATION_RENDER_CHARS + 1)
    expect(element.textContent).not.toContain('SECRET_TAIL')
  })
})
