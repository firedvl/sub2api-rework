import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import { ref } from 'vue'
import TrendChart from '../TrendChart.vue'
import { formatAxisMoney } from '@/utils/vizFormat'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@vueuse/core', async () => ({
  ...await vi.importActual<typeof import('@vueuse/core')>('@vueuse/core'),
  useElementSize: () => ({ width: ref(600), height: ref(150) }),
}))

enableAutoUnmount(afterEach)

/** The labels of the y axis from bottom to top. */
function axis(values: number[], formatAxis?: (value: number, axisMax: number) => string): string[] {
  const wrapper = mount(TrendChart, {
    props: { labels: values.map(String), series: [{ name: 'Requests', color: 'red', values }], summary: 'Requests', formatAxis },
  })
  return wrapper.findAll('g > text').map((label) => label.text())
}

describe('y axis of a trend chart', () => {
  it('formats credits at the same precision as charges', () => {
    expect(formatAxisMoney(-0.005)).toBe('$-0.005')
    expect(formatAxisMoney(-0)).toBe('$0')
    expect(formatAxisMoney(-1234)).toBe('$-1,234')
  })

  it.each([
    [[0, 0, 0], ['0', '1']],
    [[0, 1, 0], ['0', '1']],
    [[1, 2, 0], ['0', '1', '2']],
    [[3, 10, 4], ['0', '5', '10']],
    [[30, 100, 4], ['0', '25', '50', '75', '100']],
    [[400, 42000], ['0', '20K', '40K', '60K']],
  ])('marks whole numbers for %j', (values, expected) => {
    expect(axis(values)).toEqual(expected)
  })

  it.each([
    [[0, 0], ['$0', '$1']],
    [[0, 0.0000004], ['$0', '$1e-7', '$2e-7', '$3e-7', '$4e-7']],
    [[0.0012, 0.004], ['$0', '$0.001', '$0.002', '$0.003', '$0.004']],
    [[0.02, 0.01], ['$0', '$0.005', '$0.01', '$0.015', '$0.02']],
    [[0.2, 0.7], ['$0', '$0.20', '$0.40', '$0.60', '$0.80']],
    [[0.02, 0.09], ['$0', '$0.025', '$0.05', '$0.075', '$0.10']],
    [[0.5, 0.9], ['$0', '$0.25', '$0.50', '$0.75', '$1']],
    [[1200.5, 3999.2], ['$0', '$1,000', '$2,000', '$3,000', '$4,000']],
  ])('tells the amounts of %j apart', (values, expected) => {
    expect(axis(values, formatAxisMoney)).toEqual(expected)
  })
})
