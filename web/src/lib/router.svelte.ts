// Minimal hash router: "#/path/segments?query=string".

export interface Route {
  path: string;
  parts: string[];
  query: URLSearchParams;
}

function parse(): Route {
  const raw = location.hash.replace(/^#/, '') || '/';
  const [p, q = ''] = raw.split('?');
  const path = p.startsWith('/') ? p : `/${p}`;
  return { path, parts: path.split('/').filter(Boolean), query: new URLSearchParams(q) };
}

export const route = $state<Route>(parse());

window.addEventListener('hashchange', () => {
  const r = parse();
  route.path = r.path;
  route.parts = r.parts;
  route.query = r.query;
});

export function navigate(path: string, replace = false) {
  const h = `#${path}`;
  if (replace) history.replaceState(null, '', h);
  else location.hash = h;
  if (replace) window.dispatchEvent(new HashChangeEvent('hashchange'));
}

export function href(path: string): string {
  return `#${path}`;
}
