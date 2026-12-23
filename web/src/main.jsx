import { render } from 'preact'
import { useEffect, useRef, useState } from 'preact/hooks'
import { Home, Search, Watch, Library, History, PlaylistPage, ChannelPage, SettingsDialog, Icon } from './views.jsx'
import { savedTheme, applyTheme } from './api.js'
import './styles.css'

applyTheme(savedTheme())
if (import.meta.env.PROD && 'serviceWorker' in navigator) {
  addEventListener('load', () => navigator.serviceWorker.register('/sw.js').catch(() => {}))
}

function parseRoute() {
  const h = location.hash
  const m = h.match(/^#\/watch\/([A-Za-z0-9_-]{11})$/)
  if (m) return { name: 'watch', id: m[1] }
  const c = h.match(/^#\/channel\/(UC[A-Za-z0-9_-]{22})$/)
  if (c) return { name: 'channel', id: c[1] }
  const p = h.match(/^#\/playlist\/(\d+)$/)
  if (p) return { name: 'playlist', id: p[1] }
  if (h.startsWith('#/search')) return { name: 'search' }
  if (h.startsWith('#/library')) return { name: 'library' }
  if (h.startsWith('#/history')) return { name: 'history' }
  return { name: 'home' }
}

function App() {
  const [route, setRoute] = useState(parseRoute())
  const dlgRef = useRef(null)
  useEffect(() => {
    const on = () => setRoute(parseRoute())
    addEventListener('hashchange', on)
    return () => removeEventListener('hashchange', on)
  }, [])
  useEffect(() => {
    const open = () => dlgRef.current?.showModal()
    document.addEventListener('open-settings', open)
    return () => document.removeEventListener('open-settings', open)
  }, [])
  return (
    <>
      <header>
        <a class="brand" href="#/"><Icon name="play" filled /><h1>LanTube</h1></a>
        <div class="hgroup">
          {route.name === 'watch' && (
            <a class="iconbtn" href="#/" aria-label="Back to Home"><Icon name="back" /></a>
          )}
          {route.name === 'playlist' && (
            <a class="iconbtn" href="#/library" aria-label="Back to Library"><Icon name="back" /></a>
          )}
          <button class="iconbtn" aria-label="SponsorBlock settings"
            onClick={() => dlgRef.current?.showModal()}><Icon name="settings" /></button>
        </div>
      </header>
      <main class={`page-${route.name}`}>
        {route.name === 'home' && <Home />}
        {route.name === 'search' && <Search />}
        {route.name === 'library' && <Library />}
        {route.name === 'history' && <History />}
        {route.name === 'playlist' && <PlaylistPage key={route.id} id={route.id} />}
        {route.name === 'channel' && <ChannelPage key={route.id} id={route.id} />}
        {route.name === 'watch' && <Watch key={route.id} id={route.id} />}
      </main>
      <SettingsDialog dialogRef={dlgRef} />
      <nav aria-label="Main">
        <a href="#/" aria-current={route.name === 'home' ? 'page' : undefined}>
          <Icon name="home" filled={route.name === 'home'} /><span>Home</span>
        </a>
        <a href="#/search" aria-current={route.name === 'search' ? 'page' : undefined}>
          <Icon name="search" filled={route.name === 'search'} /><span>Search</span>
        </a>
        <a href="#/library" aria-current={route.name === 'library' ? 'page' : undefined}>
          <Icon name="library" filled={route.name === 'library'} /><span>Library</span>
        </a>
      </nav>
    </>
  )
}

render(<App />, document.getElementById('app'))
