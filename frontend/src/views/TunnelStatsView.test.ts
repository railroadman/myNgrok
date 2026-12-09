import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import TunnelStatsView from './TunnelStatsView.vue'

vi.mock('../api/client', () => ({ api: vi.fn() }))
vi.mock('vue-router', async (original) => ({ ...(await original<typeof import('vue-router')>()), useRoute: () => ({ params: { id: 'tun_1' } }) }))
import { api } from '../api/client'

const GiB = 1073741824
function days() {
  const result = []
  for (let i = 0; i < 30; i++) {
    const day = new Date(Date.UTC(2026, 10, 10 + i)).toISOString().slice(0, 10)
    result.push({ day, requestsTotal: 0, requestBytes: 0, responseBytes: 0, activeSeconds: 0 })
  }
  result[28] = { ...result[28], requestsTotal: 4, requestBytes: GiB / 2, activeSeconds: 3600 }
  result[29] = { ...result[29], requestsTotal: 2, responseBytes: GiB / 2, activeSeconds: 1800 }
  return result
}

function mountView() {
  return mount(TunnelStatsView, { global: { stubs: { RouterLink: true } } })
}

describe('TunnelStatsView', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.mocked(api).mockReset()
    vi.mocked(api).mockImplementation(async (path: string, init?: RequestInit) => {
      if (path === '/api/v1/tunnels') return [{ id: 'tun_1', subdomain: 'demo123', localAddress: '127.0.0.1:8080', status: 'open', agentId: 'agent_1', activeThresholdBytes: 1048576 }]
      if (path === '/api/v1/tunnels/tun_1/stats') return { tunnelId: 'tun_1', activeThresholdBytes: 1048576, days: days() }
      if (path === '/api/v1/tunnels/tun_1' && init?.method === 'PATCH') return { id: 'tun_1', activeThresholdBytes: JSON.parse(String(init.body)).activeThresholdBytes }
      throw { code: 'NOT_FOUND', message: 'unexpected ' + path }
    })
  })

  it('shows tunnel, 30-day totals and newest day first', async () => {
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.text()).toContain('demo123')
    expect(wrapper.find('[data-test="total-active"]').text()).toBe('1:30')
    expect(wrapper.find('[data-test="total-traffic"]').text()).toBe('1.00')
    const rows = wrapper.findAll('tbody tr')
    expect(rows).toHaveLength(30)
    expect(rows[0].text()).toContain('2026-12-09')
    expect(rows[0].text()).toContain('0:30')
    expect(rows[0].text()).toContain('0.50')
    expect(rows[29].text()).toContain('2026-11-10')
  })

  it('prefills threshold in MB and saves it as bytes', async () => {
    const wrapper = mountView()
    await flushPromises()
    const input = wrapper.find('input[type="number"]')
    expect((input.element as HTMLInputElement).value).toBe('1')
    await input.setValue('2.5')
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(api).toHaveBeenCalledWith('/api/v1/tunnels/tun_1', expect.objectContaining({ method: 'PATCH', body: '{"activeThresholdBytes":2621440}' }))
  })

  it('rejects a zero threshold without calling the API', async () => {
    const wrapper = mountView()
    await flushPromises()
    await wrapper.find('input[type="number"]').setValue('0')
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain('Threshold must be greater than 0')
    expect(vi.mocked(api).mock.calls.some(([, init]) => init?.method === 'PATCH')).toBe(false)
  })

  it('shows the API error when saving fails', async () => {
    const wrapper = mountView()
    await flushPromises()
    vi.mocked(api).mockRejectedValueOnce({ code: 'INVALID_THRESHOLD', message: 'threshold too large' })
    await wrapper.find('input[type="number"]').setValue('5')
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain('threshold too large')
  })
})
