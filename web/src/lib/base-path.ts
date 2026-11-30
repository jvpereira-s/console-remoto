/** Runtime base emitted by the server from RDPANEL_PUBLIC_URL; never from request headers. */
export function basePath(): string {
  const href = document.querySelector("base")?.getAttribute("href");
  return href ? new URL(href, window.location.origin).pathname.replace(/\/$/, "") : "";
}
export function panelPath(path: string): string {
  const base = basePath();
  if (!path.startsWith("/") || path.startsWith("//") || (base && (path === base || path.startsWith(base + "/")))) return path;
  return base + path;
}
