/** Thin seam so tests can assert checkout redirects without navigating jsdom. */
export function redirectTo(url: string): void {
  window.location.assign(url);
}
