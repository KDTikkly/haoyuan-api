/**
 * portfolio-backend/server.js
 * 轻量 Node.js API 服务，替代旧 Go 二进制
 * 支持双语 projects.json（title/subtitle/description 为 { zh, en } 对象）
 */

const http = require('http')
const fs   = require('fs')
const path = require('path')
const url  = require('url')

const PORT        = process.env.PORT || 8080
const DATA_DIR    = path.join(__dirname, 'data')
const PROJECTS_FILE = path.join(DATA_DIR, 'projects.json')

// ── CORS headers ─────────────────────────────────────────────────────────────
const ALLOWED_ORIGINS = (process.env.ALLOWED_ORIGINS || '').split(',').filter(Boolean)
const DEFAULT_ORIGINS = [
  'http://localhost:5173',
  'http://localhost:3000',
  'http://localhost:4173',
]
const allowedOrigins = ALLOWED_ORIGINS.length ? ALLOWED_ORIGINS : DEFAULT_ORIGINS

function setCORS(req, res) {
  const origin = req.headers.origin || ''
  if (allowedOrigins.includes(origin)) {
    res.setHeader('Access-Control-Allow-Origin', origin)
  }
  res.setHeader('Access-Control-Allow-Methods', 'GET, OPTIONS')
  res.setHeader('Access-Control-Allow-Headers', 'Origin, Content-Type, Accept')
  res.setHeader('Vary', 'Origin')
}

// ── Helpers ───────────────────────────────────────────────────────────────────
function pick(field, lang) {
  if (typeof field === 'object' && field !== null) {
    return lang === 'en' ? (field.en || field.zh || '') : (field.zh || field.en || '')
  }
  return field || ''
}

function loadProjects() {
  const raw = fs.readFileSync(PROJECTS_FILE, 'utf8')
  return JSON.parse(raw)
}

function toResponse(p, lang) {
  return {
    id:             p.id,
    title:          pick(p.title, lang),
    subtitle:       pick(p.subtitle, lang),
    tags:           p.tags || [],
    cover:          p.cover || '',
    description:    pick(p.description, lang),
    content_type:   p.content_type || '',
    media:          p.media || [],
    external_links: p.external_links || [],
    featured:       !!p.featured,
    date:           p.date || '',
  }
}

function sendJSON(res, status, data) {
  const body = JSON.stringify(data)
  res.writeHead(status, { 'Content-Type': 'application/json; charset=utf-8' })
  res.end(body)
}

// ── Request handler ───────────────────────────────────────────────────────────
const server = http.createServer((req, res) => {
  setCORS(req, res)

  if (req.method === 'OPTIONS') {
    res.writeHead(204)
    return res.end()
  }

  const parsed   = url.parse(req.url, true)
  const pathname = parsed.pathname
  const lang     = parsed.query.lang === 'en' ? 'en' : 'zh'

  // Health check
  if (pathname === '/health') {
    return sendJSON(res, 200, { status: 'ok' })
  }

  // Static assets
  if (pathname.startsWith('/assets/')) {
    const filePath = path.join(DATA_DIR, 'assets', pathname.replace('/assets/', ''))
    if (fs.existsSync(filePath)) {
      const ext = path.extname(filePath).toLowerCase()
      const mime = {
        '.png': 'image/png', '.jpg': 'image/jpeg', '.jpeg': 'image/jpeg',
        '.gif': 'image/gif', '.svg': 'image/svg+xml', '.webp': 'image/webp',
      }[ext] || 'application/octet-stream'
      res.writeHead(200, { 'Content-Type': mime })
      return fs.createReadStream(filePath).pipe(res)
    }
    return sendJSON(res, 404, { error: 'asset not found' })
  }

  // GET /api/projects
  const matchList    = pathname.match(/^\/api\/projects$/)
  // GET /api/projects/:id/content
  const matchContent = pathname.match(/^\/api\/projects\/([^/]+)\/content$/)
  // GET /api/projects/:id
  const matchOne     = pathname.match(/^\/api\/projects\/([^/]+)$/)

  try {
    const projects = loadProjects()

    if (matchList) {
      const tag = parsed.query.tag || ''
      let result = projects
      if (tag && tag !== 'All') {
        result = projects.filter(p => p.tags && p.tags.includes(tag))
      }
      return sendJSON(res, 200, { data: result.map(p => toResponse(p, lang)), total: result.length })
    }

    if (matchContent) {
      const id = matchContent[1]
      const p  = projects.find(x => x.id === id)
      if (!p) return sendJSON(res, 404, { error: 'project not found' })

      const contentPath = p.content_path
      let filePath = typeof contentPath === 'object'
        ? (lang === 'en' ? contentPath.en : contentPath.zh)
        : contentPath

      // Resolve relative to DATA_DIR parent (backend root)
      filePath = path.isAbsolute(filePath) ? filePath : path.join(__dirname, filePath)

      if (!fs.existsSync(filePath)) {
        // Fallback to other lang
        const fb = typeof contentPath === 'object'
          ? (lang === 'en' ? contentPath.zh : contentPath.en)
          : null
        if (fb) {
          const fbPath = path.isAbsolute(fb) ? fb : path.join(__dirname, fb)
          if (fs.existsSync(fbPath)) {
            res.writeHead(200, { 'Content-Type': 'text/markdown; charset=utf-8' })
            return fs.createReadStream(fbPath).pipe(res)
          }
        }
        return sendJSON(res, 404, { error: 'content file not found' })
      }
      res.writeHead(200, { 'Content-Type': 'text/markdown; charset=utf-8' })
      return fs.createReadStream(filePath).pipe(res)
    }

    if (matchOne) {
      const id = matchOne[1]
      const p  = projects.find(x => x.id === id)
      if (!p) return sendJSON(res, 404, { error: 'project not found' })
      return sendJSON(res, 200, toResponse(p, lang))
    }

    sendJSON(res, 404, { error: 'not found' })
  } catch (err) {
    console.error(err)
    sendJSON(res, 500, { error: err.message })
  }
})

server.listen(PORT, () => {
  console.log(`Portfolio API (Node.js) running on :${PORT}`)
})
