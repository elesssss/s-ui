import { describe, expect, it } from 'vitest'
import { createClient, shuffleConfigs } from '@/types/clients'
import { createInbound, type L2TP } from '@/types/inbounds'
import { l2tpConnectionLinks, validPrivatePool } from './l2tpConnection'

describe('L2TP/IPsec', () => {
  it('uses one ordinary password for new clients and full resets', () => {
    const config = createClient().config!
    const check = () => {
      expect(config.l2tp.password).toMatch(/^[A-Za-z0-9]{10}$/)
      expect(config.l2tp.password).toBe(config.mixed.password)
      expect(config.l2tp.password).toBe(config.hysteria.auth_str)
      expect(config.l2tp.password).toBe(config.tuic.password)
    }
    check()
    shuffleConfigs(config)
    check()
    const before = config.mixed.password
    shuffleConfigs(config, 'l2tp')
    expect(config.mixed.password).toBe(before)
    expect(config.l2tp.password).not.toBe(before)
  })

  it('prefers saved passwords and preserves a custom PSK', () => {
    const config = { socks: { password: 'old' }, hysteria: { auth_str: 'other' } }
    expect(createClient({ config }).config?.l2tp.password).toBe('old')
    const vpn = createInbound('l2tp') as L2TP
    expect(vpn.psk).toMatch(/^[A-Za-z0-9]{32}$/)
    expect((createInbound('l2tp', { ...vpn, psk: 'custom' }) as L2TP).psk).toBe('custom')
    expect(validPrivatePool(vpn.pool)).toBe(true)
    expect(validPrivatePool('10.0.0.5/24')).toBe(false)
    expect(validPrivatePool('192.0.2.0/24')).toBe(false)
  })

  it('shows only bound credentials without writing to client links', () => {
    const client = createClient({ name: 'alice', inbounds: [4], config: { l2tp: { password: 'saved' } } })
    const vpn = createInbound('l2tp', { id: 4, public_ip: '192.0.2.5', listen_port: 1500 } as Partial<L2TP>)
    const links = l2tpConnectionLinks(client, [vpn, { ...vpn, id: 5 }])
    expect(links).toHaveLength(1)
    expect(links[0].uri).toContain('UDP 1500')
    expect(links[0].uri).toContain('Password: saved')
    expect(client.links).toEqual([])
    expect(l2tpConnectionLinks({ ...client, config: {} }, [vpn])).toEqual([])
  })
})
