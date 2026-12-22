import { render } from 'preact'
import { useEffect, useRef, useState } from 'preact/hooks'
import { Home, Search, Watch, SettingsDialog } from './views.jsx'
import './styles.css'

function parseRoute() {
  const h = location.hash
  const m = h.match(/^#\/watch\/([A-Za-z0-9_-]{11})$/)
  if (m) return { name: 'watch', id: m[1] }
  if (h.startsWith('#/search')) return { name: 'search' }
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
        <a href="#/"><h1>LanTube</h1></a>
        <div class="hgroup">
          {route.name === 'watch' && <a class="chip" href="#/">Home</a>}
          <button class="iconbtn" aria-label="SponsorBlock settings"
            onClick={() => dlgRef.current?.showModal()}>⚙</button>
        </div>
      </header>
      <main>
        {route.name === 'home' && <Home />}
        {route.name === 'search' && <Search />}
        {route.name === 'watch' && <Watch key={route.id} id={route.id} />}
      </main>
      <SettingsDialog dialogRef={dlgRef} />
      <nav aria-label="Main">
        <a href="#/" aria-current={route.name === 'home' ? 'page' : undefined}>Home</a>
        <a href="#/search" aria-current={route.name === 'search' ? 'page' : undefined}>Search</a>
      </nav>
    </>
  )
}

render(<App />, document.getElementById('app'))
