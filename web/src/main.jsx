import { render } from 'preact'
import { useEffect, useState } from 'preact/hooks'
import { Home, Search, Watch } from './views.jsx'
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
  useEffect(() => {
    const on = () => setRoute(parseRoute())
    addEventListener('hashchange', on)
    return () => removeEventListener('hashchange', on)
  }, [])
  return (
    <>
      <main>
        <header>
          <a href="#/"><h1>LanTube</h1></a>
          {route.name === 'watch' && <a class="chip" href="#/">Home</a>}
        </header>
        {route.name === 'home' && <Home />}
        {route.name === 'search' && <Search />}
        {route.name === 'watch' && <Watch id={route.id} />}
      </main>
      <nav aria-label="Main">
        <a href="#/" aria-current={route.name === 'home' ? 'page' : undefined}>Home</a>
        <a href="#/search" aria-current={route.name === 'search' ? 'page' : undefined}>Search</a>
      </nav>
    </>
  )
}

render(<App />, document.getElementById('app'))
