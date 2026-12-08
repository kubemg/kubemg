/** The Kubernetes name a group is proposed with: lowercase, every run of other
    characters one '-', trimmed, cut to a label. It mirrors the server's own
    slug (db.TeamGroupSlug) so what the form shows is what is stored, and it is
    only a default: the administrator can type another. */
export function teamGroupSlug(display: string): string {
  let out = ''
  let dash = false
  for (const ch of display.toLowerCase()) {
    if ((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9')) {
      out += ch
      dash = false
    } else if (!dash && out.length > 0) {
      out += '-'
      dash = true
    }
  }
  out = out.replace(/-+$/, '')
  if (out.length > 63) out = out.slice(0, 63).replace(/-+$/, '')
  return out
}

/** Whether a name can be asserted to a cluster as kubemg:g:<name>: an RFC 1123
    label, at most 63 characters. The server holds the same rule. */
export function validTeamGroupName(name: string): boolean {
  return /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(name)
}
