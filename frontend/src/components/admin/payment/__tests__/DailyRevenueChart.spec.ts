import { expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { ref } from 'vue'
import DailyRevenueChart from '../DailyRevenueChart.vue'
import { formatMoney } from '../orderDisplay'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@vueuse/core', () => ({ useElementSize: () => ({ width: ref(600) }) }))

it('keeps fractional revenue ticks distinct across currencies and order counts', async () => {
  const wrapper = mount(DailyRevenueChart, {
    props: { data: [{ date: '2026-03-08', amount: { EUR: 0.02, USD: 0.04 }, count: 2 }] },
  })
  const ticks = () => wrapper.findAll('g > text').map(label => label.text())
  const buttons = wrapper.findAll('button')
  expect(ticks()).toEqual(['0', '0.005', '0.01', '0.015', '0.02'])
  await wrapper.get('svg').trigger('keydown', { key: 'ArrowRight' })
  expect(wrapper.get('.trend-tip-row b').text()).toBe(formatMoney('EUR', 0.02))
  await buttons[1].trigger('click')
  expect(ticks()).toEqual(['0', '0.01', '0.02', '0.03', '0.04'])
  await buttons[2].trigger('click')
  expect(ticks()).toEqual(['0', '1', '2'])
  wrapper.unmount()
})
