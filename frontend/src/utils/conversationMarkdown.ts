import DOMPurify from 'dompurify'
import { Marked } from 'marked'

export const MAX_CONVERSATION_RENDER_CHARS = 256 * 1024

function escapeHTML(text: string): string {
  return text.replace(/[&<>"']/g, character => ({
    '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;'
  })[character]!)
}

// A local parser avoids changing the renderer used by other product surfaces.
const parser = new Marked({
  gfm: true,
  breaks: true,
  renderer: {
    html: ({ text }) => escapeHTML(text),
    image: () => ''
  }
})

/** Render untrusted final-answer text, without loading embedded resources. */
export function renderConversationMarkdown(text: string): string {
  const bounded = text.slice(0, MAX_CONVERSATION_RENDER_CHARS)
  let html: string
  try {
    html = parser.parse(bounded, { async: false })
  } catch {
    // Malformed/deep Markdown remains readable text and never becomes raw HTML.
    html = `<p>${escapeHTML(bounded).replace(/\n/g, '<br>')}</p>`
  }
  const fragment = DOMPurify.sanitize(html, {
    ALLOWED_TAGS: [
      'p', 'br', 'strong', 'em', 'del', 'blockquote', 'ul', 'ol', 'li',
      'pre', 'code', 'hr', 'h1', 'h2', 'h3', 'h4', 'h5', 'h6',
      'table', 'thead', 'tbody', 'tr', 'th', 'td', 'a'
    ],
    ALLOWED_ATTR: ['href', 'title', 'start'],
    ALLOW_DATA_ATTR: false,
    ALLOW_ARIA_ATTR: false,
    RETURN_DOM_FRAGMENT: true
  })
  if (!fragment) return ''
  for (const link of fragment.querySelectorAll('a')) {
    const href = link.getAttribute('href') ?? ''
    let allowed = false
    const hasControlOrSpace = Array.from(href).some(character => character.charCodeAt(0) <= 32 || character.charCodeAt(0) === 127)
    if (/^https?:\/\//i.test(href) && !hasControlOrSpace) {
      try {
        const url = new URL(href)
        allowed = (url.protocol === 'http:' || url.protocol === 'https:') && !url.username && !url.password
      } catch { /* Keep unsafe links as text. */ }
    }
    if (allowed) {
      link.setAttribute('target', '_blank')
      link.setAttribute('rel', 'noopener noreferrer')
      link.setAttribute('referrerpolicy', 'no-referrer')
    } else {
      link.removeAttribute('href')
    }
  }
  const container = document.createElement('div')
  container.append(fragment)
  return container.innerHTML
}
