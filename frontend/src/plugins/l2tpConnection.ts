import type { Client, Link } from '@/types/clients'
import type { Inbound, L2TP } from '@/types/inbounds'

export function validIPv4(value: string, wildcard = false): boolean {
  const parts = value?.split('.')
  if (parts?.length !== 4 || parts.some(v => !/^(0|[1-9]\d{0,2})$/.test(v) || Number(v) > 255)) return false
  const first = Number(parts[0])
  return (wildcard || value !== '0.0.0.0') && value !== '255.255.255.255' && (first < 224 || first > 239)
}

export function validIKEPort(port: number): boolean {
  return Number.isInteger(port) && port > 0 && port <= 65535 && port !== 4500
}

export function validPrivatePool(value: string): boolean {
  const parts = value?.split('/')
  if (parts?.length !== 2 || !validIPv4(parts[0]) || !/^(1[6-9]|2\d)$/.test(parts[1])) return false
  const [a, b, c, d] = parts[0].split('.').map(Number)
  const privateRange = a === 10 || (a === 172 && b >= 16 && b <= 31) || (a === 192 && b === 168)
  return privateRange && (c * 256 + d) % (2 ** (32 - Number(parts[1]))) === 0
}

export function l2tpConnectionLinks(client: Client, inbounds: Inbound[]): Link[] {
  const password = client.config?.l2tp?.password
  if (!client.name || typeof password !== 'string' || !password) return []
  const bound = new Set(client.inbounds)
  const result: Link[] = []
  for (const inbound of inbounds) {
    if (inbound.type !== 'l2tp' || !bound.has(inbound.id)) continue
    const vpn = inbound as L2TP
    if (!validIPv4(vpn.public_ip) || !vpn.psk || !validIKEPort(vpn.listen_port ?? 500)) continue
    result.push({
      type: 'local',
      remark: `${vpn.tag} (L2TP/IPsec)`,
      uri: [
        'L2TP/IPsec (MS-CHAPv2)',
        `Server: ${vpn.public_ip}`,
        `IKE: UDP ${vpn.listen_port ?? 500}`,
        'NAT-T: UDP 4500',
        'L2TP: UDP 1701 (inside IPsec)',
        `PSK: ${vpn.psk}`,
        `Username: ${client.name}`,
        `Password: ${password}`,
      ].join('\n'),
    })
  }
  return result
}
