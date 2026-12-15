<template>
  <AppLayout>
    <div class="viz-toolbar stats-toolbar" role="toolbar" :aria-label="t('admin.viz.tabs.label')">
      <div class="viz-seg" role="group" :aria-label="t('admin.viz.tabs.label')">
        <button type="button" data-testid="stats-tab-usage" :aria-pressed="view === 'usage'" @click="setView('usage')">
          {{ t('admin.viz.tabs.usage') }}
        </button>
        <button type="button" data-testid="stats-tab-capacity" :aria-pressed="view === 'capacity'" @click="setView('capacity')">
          {{ t('admin.viz.tabs.capacity') }}
        </button>
      </div>

      <template v-if="view === 'usage'">
        <div class="viz-seg" role="group" :aria-label="t('admin.viz.rangeLabel')">
          <button
            v-for="option in RANGE_KEYS"
            :key="option"
            type="button"
            :data-testid="`stats-range-${option}`"
            :aria-pressed="range === option"
            @click="setRange(option)"
          >
            {{ t(`admin.viz.ranges.${option}`) }}
          </button>
        </div>
        <span class="stats-grow"></span>
        <div v-if="loaded" class="stats-period" data-testid="stats-period">
          <span>{{ periodLabel }}</span>
          <time :datetime="anchor.toISOString()">{{ t('admin.viz.asOf', { time: updatedTime }) }}</time>
        </div>
        <label class="stats-compare">
          <Toggle v-model="compare" :disabled="usageLoading" />
          <span>{{ t('admin.viz.compare') }}</span>
        </label>
        <button type="button" class="app-icon-button" :aria-label="t('admin.viz.refresh')" :title="t('admin.viz.refresh')" :disabled="usageLoading" @click="loadUsage">
          <Icon name="refresh" size="sm" :class="{ 'animate-spin': usageLoading }" />
        </button>
      </template>
    </div>

    <StatsCapacitySection
      v-if="view === 'capacity'"
      :accounts="fleet.accounts.value"
      :usage-by-account-id="fleet.usageByAccountId.value"
      :errors-by-account-id="fleet.errorsByAccountId.value"
      :loading="fleet.loading.value"
      :error="fleet.error.value"
      @retry="fleet.load"
    />

    <template v-else>
      <div v-if="usageError" class="viz-card viz-state" role="alert" data-testid="stats-usage-error">
        <span>{{ t('admin.stats.usage.loadFailed') }}</span>
        <button type="button" class="btn btn-secondary" @click="loadUsage">{{ t('admin.dashboard.retry') }}</button>
      </div>
      <div v-else-if="usageLoading && !loaded" class="viz-state" role="status">
        <LoadingSpinner size="sm" />
        <span>{{ t('admin.stats.usage.loading') }}</span>
      </div>

      <template v-if="loaded">
        <div v-if="compare && !comparisonAvailable && !usageLoading" class="stats-note" role="status">
          {{ t('admin.viz.comparisonUnavailable') }}
        </div>
        <dl class="viz-kpis stats-summary" data-testid="stats-kpis" :aria-busy="usageLoading">
          <div v-for="kpi in kpis" :key="kpi.key" class="viz-kpi">
            <dt class="viz-kpi-label">
              <Icon :name="kpi.icon" size="sm" />
              {{ kpi.label }}
            </dt>
            <dd class="viz-kpi-row">
              <span class="viz-kpi-value"><CountUp :value="kpi.value" :format="kpi.format" /></span>
              <span
                class="viz-delta"
                :class="kpi.delta ? `is-${kpi.delta.tone}` : ''"
                :title="kpi.delta ? t('admin.viz.vsPrevious', { range: t(`admin.viz.ranges.${range}`) }) : undefined"
              >
                <template v-if="kpi.delta">
                  <Icon v-if="kpi.delta.tone !== 'flat'" :name="kpi.delta.up ? 'arrowUp' : 'arrowDown'" size="xs" />
                  {{ kpi.delta.text }}
                </template>
              </span>
            </dd>
            <dd class="stats-detail">
              <span>{{ kpi.detailLabel }}</span>
              <b>{{ kpi.detailValue }}</b>
            </dd>
          </div>
        </dl>

        <div class="viz-grid ui-stagger">
          <section class="viz-card viz-span-8" aria-labelledby="stats-traffic" data-testid="stats-traffic">
            <header class="viz-card-head">
              <h2 id="stats-traffic" class="viz-card-title">{{ t('admin.viz.traffic') }}</h2>
              <div class="viz-card-tools">
                <span v-if="showComparison && !tableView" class="viz-key">
                  <i style="background: var(--operator-series-muted)"></i>{{ t('admin.viz.previous') }}
                </span>
                <div class="viz-seg" role="group" :aria-label="t('admin.viz.metric')">
                  <button
                    v-for="option in METRIC_KEYS"
                    :key="option"
                    type="button"
                    :data-testid="`stats-metric-${option}`"
                    :aria-pressed="metric === option"
                    @click="metric = option"
                  >
                    {{ t(`admin.viz.${option}`) }}
                  </button>
                </div>
                <button
                  type="button"
                  class="app-icon-button"
                  :aria-pressed="tableView"
                  :aria-label="tableView ? t('admin.viz.showChart') : t('admin.viz.showTable')"
                  :title="tableView ? t('admin.viz.showChart') : t('admin.viz.showTable')"
                  @click="tableView = !tableView"
                >
                  <Icon :name="tableView ? 'chartBar' : 'document'" size="sm" />
                </button>
              </div>
            </header>
            <div class="viz-card-body">
              <div v-if="tableView" class="stats-table-wrap">
                <table class="stats-table">
                  <thead>
                    <tr>
                      <th>{{ t('admin.viz.columns.period') }}</th>
                      <th class="is-number">{{ t(`admin.viz.${metric}`) }}</th>
                      <th v-if="showComparison" class="is-number">{{ t('admin.viz.previous') }}</th>
                    </tr>
                  </thead>
                  <tbody>
                    <tr v-for="(tip, index) in traffic.tips" :key="tip">
                      <td>{{ tip }}</td>
                      <td class="is-number">{{ metricFormat(traffic.values[index]) }}</td>
                      <td v-if="showComparison" class="is-number is-muted">{{ metricFormat(traffic.previous[index] ?? 0) }}</td>
                    </tr>
                  </tbody>
                </table>
              </div>
              <TrendChart
                v-else
                :labels="traffic.labels"
                :tips="traffic.tips"
                :series="trafficSeries"
                :summary="`${t(`admin.viz.${metric}`)} · ${t(`admin.viz.ranges.${range}`)}`"
                :height="236"
                :format-value="metricFormat"
                :format-axis="metric === 'cost' ? formatAxisMoney : formatAxisNumber"
              />
            </div>
            <footer class="viz-card-foot">
              <span>{{ t('admin.viz.total') }} <b>{{ metricFormat(trafficTotal) }}</b></span>
              <span v-if="trafficPeak">{{ t('admin.viz.peak') }} <b>{{ metricFormat(trafficPeak.value) }}</b> · {{ trafficPeak.tip }}</span>
            </footer>
          </section>

          <section class="viz-card viz-span-4" aria-labelledby="stats-share" data-testid="stats-share">
            <header class="viz-card-head">
              <h2 id="stats-share" class="viz-card-title">{{ shareByProvider ? t('admin.viz.providers') : t('admin.viz.groups') }}</h2>
            </header>
            <div class="viz-card-body stats-fill">
              <div v-if="!share.length" class="viz-state">{{ t('admin.viz.noData') }}</div>
              <template v-else>
                <div class="viz-share" role="img" :aria-label="shareByProvider ? t('admin.viz.providers') : t('admin.viz.groups')">
                  <i
                    v-for="item in share"
                    :key="item.key"
                    :style="{ flex: item.requests, background: item.color }"
                    :title="`${item.name} · ${formatPercent(item.fraction)} · ${formatCompact(item.requests)}`"
                  ></i>
                </div>
                <ul class="viz-rows">
                  <li v-for="item in share" :key="item.key" class="viz-row" :title="`${formatCompact(item.requests)} ${t('admin.viz.requests').toLowerCase()} · ${formatCompact(item.tokens)} ${t('admin.viz.tokens').toLowerCase()}`">
                    <span class="viz-row-name">
                      <ProviderMark v-if="shareByProvider" :platform="item.key" :size="28" />
                      <i v-else :style="{ background: item.color }"></i>
                      <span>{{ item.name }}</span>
                    </span>
                    <span class="viz-row-value"><b>{{ formatPercent(item.fraction) }}</b><small>{{ formatCompact(item.requests) }}</small></span>
                  </li>
                </ul>
              </template>
            </div>
          </section>

          <section class="viz-card viz-span-4" aria-labelledby="stats-top" data-testid="stats-top">
            <header class="viz-card-head">
              <h2 id="stats-top" class="viz-card-title">{{ t(topTab === 'keys' ? 'admin.viz.byTokens' : 'admin.viz.byRequests') }}</h2>
              <div class="viz-card-tools">
                <div class="viz-seg" role="group" :aria-label="t('admin.viz.top')">
                  <button type="button" :aria-pressed="topTab === 'models'" @click="topTab = 'models'">{{ t('admin.viz.models') }}</button>
                  <button type="button" data-testid="stats-top-keys" :aria-pressed="topTab === 'keys'" @click="topTab = 'keys'">{{ t('admin.viz.apiKeys') }}</button>
                </div>
              </div>
            </header>
            <div class="viz-card-body">
              <div v-if="topTab === 'keys' && keysError" class="viz-state" role="alert">
                <span>{{ t('admin.viz.loadFailed') }}</span>
                <button type="button" class="btn btn-secondary btn-sm" @click="loadKeys">{{ t('admin.viz.retry') }}</button>
              </div>
              <div v-else-if="!topRows.length" class="viz-state">
                <LoadingSpinner v-if="topTab === 'keys' && keysLoading" size="sm" />
                <span v-else>{{ t('admin.viz.noData') }}</span>
              </div>
              <ul v-else class="viz-hbars">
                <li v-for="(row, index) in topRows" :key="row.key" class="viz-hbar" :title="row.detail">
                  <span class="viz-row-name">
                    <ProviderMark :platform="row.platform" :size="22">
                      <Icon :name="topTab === 'keys' ? 'key' : 'cube'" size="xs" />
                    </ProviderMark>
                    <span class="font-mono text-[0.8125rem]">{{ row.name }}</span>
                  </span>
                  <span class="viz-row-value">{{ formatCompact(row.value) }}<small v-if="row.fraction !== null">{{ formatPercent(row.fraction) }}</small></span>
                  <span class="viz-hbar-track">
                    <i :style="{ width: `${row.width}%`, background: row.color, animationDelay: `${index * 40}ms` }"></i>
                  </span>
                </li>
              </ul>
            </div>
          </section>

          <section class="viz-card viz-span-4" aria-labelledby="stats-performance" data-testid="stats-performance">
            <header class="viz-card-head">
              <h2 id="stats-performance" class="viz-card-title">{{ t('admin.viz.performance') }}</h2>
              <div class="viz-card-tools">
                <div class="viz-seg" role="group" :aria-label="t('admin.viz.performance')">
                  <button
                    v-for="option in performanceTabs"
                    :key="option"
                    type="button"
                    :data-testid="`stats-performance-${option}`"
                    :aria-pressed="performanceTab === option"
                    @click="performanceChoice = option"
                  >
                    {{ t(`admin.viz.${option}`) }}
                  </button>
                </div>
              </div>
            </header>
            <div class="viz-card-body">
              <template v-if="performanceTab === 'latency' && ops.overview">
                <dl class="viz-percentiles">
                  <div v-for="item in percentiles" :key="item.label">
                    <small>{{ item.label }}</small>
                    <b>{{ item.text }}</b>
                  </div>
                </dl>
                <TrendChart
                  v-if="histogram.values.length"
                  type="bar"
                  :labels="histogram.labels"
                  :series="[{ name: t('admin.viz.requests'), color: 'var(--operator-accent)', values: histogram.values }]"
                  :summary="t('admin.viz.latencyLabel')"
                  :height="190"
                  :format-value="formatInt"
                />
              </template>

              <template v-else-if="performanceTab === 'errors' && ops.overview">
                <div class="viz-big">
                  <b>{{ formatPercent(ops.overview.error_rate, 2) }}</b>
                  <span>{{ t('admin.viz.failedOf', { failed: formatInt(ops.overview.error_count_total), total: formatCompact(ops.overview.request_count_total) }) }}</span>
                </div>
                <div v-if="!errorRows.length" class="viz-state">{{ t('admin.viz.noData') }}</div>
                <ul v-else class="viz-hbars">
                  <li v-for="(row, index) in errorRows" :key="row.code" class="viz-hbar">
                    <span class="viz-row-name"><span>{{ t('admin.viz.httpStatus', { code: row.code }) }}</span></span>
                    <span class="viz-row-value">{{ formatInt(row.total) }}</span>
                    <span class="viz-hbar-track">
                      <i :style="{ width: `${row.width}%`, background: 'var(--operator-destructive-fill)', animationDelay: `${index * 40}ms` }"></i>
                    </span>
                  </li>
                </ul>
              </template>

              <template v-else>
                <div class="viz-big">
                  <b>{{ formatPercent(cacheHitRate) }}</b>
                  <span>{{ t('admin.viz.cacheHit') }}</span>
                </div>
                <div class="viz-share" role="img" :aria-label="t('admin.viz.tokens')">
                  <i
                    v-for="item in tokenTypes"
                    :key="item.key"
                    :style="{ flex: Math.max(item.value, 0.0001), background: item.color }"
                    :title="`${item.name} · ${formatCompact(item.value)}`"
                  ></i>
                </div>
                <ul class="viz-rows">
                  <li v-for="item in tokenTypes" :key="item.key" class="viz-row">
                    <span class="viz-row-name"><i :style="{ background: item.color }"></i><span>{{ item.name }}</span></span>
                    <span class="viz-row-value"><b>{{ formatCompact(item.value) }}</b><small>{{ formatPercent(item.fraction) }}</small></span>
                  </li>
                </ul>
              </template>
            </div>
            <footer v-if="performanceTab === 'latency' && ops.overview?.ttft?.p50_ms != null" class="viz-card-foot">
              <span>{{ t('admin.viz.firstToken') }} <b>{{ formatDuration(ops.overview.ttft.p50_ms) }}</b></span>
            </footer>
          </section>

          <section class="viz-card viz-span-4" aria-labelledby="stats-busy" data-testid="stats-busy">
            <header class="viz-card-head">
              <h2 id="stats-busy" class="viz-card-title">{{ t('admin.viz.busyHours') }}</h2>
              <span class="stats-context">{{ t('admin.viz.ranges.d7') }}</span>
              <div class="viz-card-tools stats-heat-scale" aria-hidden="true">
                <i v-for="step in 5" :key="step" :style="{ background: `var(--operator-heat-${step})` }"></i>
              </div>
            </header>
            <div class="viz-card-body">
              <div v-if="heatError" class="viz-state" role="status">{{ t('admin.viz.loadFailed') }}</div>
              <HeatGrid
                v-else
                :rows="heat.rows"
                :summary="t('admin.viz.busyHoursLabel', { peak: heat.peak || '–' })"
                :format-value="formatInt"
              />
            </div>
            <footer v-if="heat.peak" class="viz-card-foot">
              <span>{{ t('admin.viz.peak') }} <b>{{ heat.peak }}</b></span>
            </footer>
          </section>
        </div>
      </template>
    </template>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import { useAdminSettingsStore } from '@/stores/adminSettings'
import AppLayout from '@/components/layout/AppLayout.vue'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import Toggle from '@/components/common/Toggle.vue'
import Icon from '@/components/icons/Icon.vue'
import StatsCapacitySection from '@/components/admin/StatsCapacitySection.vue'
import HeatGrid from '@/components/viz/HeatGrid.vue'
import ProviderMark from '@/components/viz/ProviderMark.vue'
import CountUp from '@/components/ui/CountUp.vue'
import TrendChart, { type TrendSeries } from '@/components/viz/TrendChart.vue'
import { useAccountFleet } from '@/composables/useAccountFleet'
import { providerColor, providerName, providerOfModel } from '@/utils/providerSeries'
import {
  addDays,
  bucketTrend,
  localDateString,
  startOfDay,
  sumBuckets,
  type TrendBucket,
} from '@/utils/trendBuckets'
import {
  formatAxisMoney,
  formatAxisNumber,
  formatCompact,
  formatDuration,
  formatInt,
  formatMoney,
  formatPercent,
  relativeChange,
} from '@/utils/vizFormat'
import type { ApiKeyUsageTrendPoint, GroupStat, ModelStat, TrendDataPoint } from '@/types'
import type {
  OpsDashboardOverview,
  OpsErrorDistributionItem,
  OpsLatencyHistogramBucket,
  OpsThroughputPlatformBreakdownItem,
} from '@/api/admin/ops'

type IconName = InstanceType<typeof Icon>['$props']['name']
type RangeKey = 'today' | 'd7' | 'd30' | 'd90'
type MetricKey = 'requests' | 'tokens' | 'cost'
type PerformanceKey = 'latency' | 'errors' | 'tokens'
type StatsViewKey = 'usage' | 'capacity'

// Each range is whole calendar days in the viewer's time zone, matching the API.
const RANGES: Record<RangeKey, { days: number; stepHours: number; granularity: 'hour' | 'day' }> = {
  today: { days: 1, stepHours: 1, granularity: 'hour' },
  d7: { days: 7, stepHours: 6, granularity: 'hour' },
  d30: { days: 30, stepHours: 24, granularity: 'day' },
  d90: { days: 90, stepHours: 24, granularity: 'day' },
}
const RANGE_KEYS = Object.keys(RANGES) as RangeKey[]
const METRIC_KEYS: MetricKey[] = ['requests', 'tokens', 'cost']
const TOP_ROWS = 6

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const adminSettingsStore = useAdminSettingsStore()
const fleet = useAccountFleet(() => t('admin.stats.capacity.snapshotFailed'))

const view = computed<StatsViewKey>(() => (route.query.view === 'capacity' ? 'capacity' : 'usage'))
const range = ref<RangeKey>('d7')
const metric = ref<MetricKey>('requests')
const compare = ref(true)
const tableView = ref(false)
const topTab = ref<'models' | 'keys'>('models')
const performanceChoice = ref<PerformanceKey | null>(null)

const usageLoading = ref(false)
const usageError = ref(false)
const loaded = ref(false)
const comparisonAvailable = ref(false)
const showComparison = computed(() => compare.value && comparisonAvailable.value)
const heatError = ref(false)
const keysError = ref(false)
const anchor = ref(new Date())
const trend = shallowRef<TrendDataPoint[]>([])
const previousTrend = shallowRef<TrendDataPoint[]>([])
const models = shallowRef<ModelStat[]>([])
const groups = shallowRef<GroupStat[]>([])
const averageDuration = ref<number | null>(null)
const previousAverageDuration = ref<number | null>(null)
const heatTrend = shallowRef<TrendDataPoint[]>([])
const keyTrend = shallowRef<ApiKeyUsageTrendPoint[]>([])
const keysLoading = ref(false)
const ops = ref<{
  overview: OpsDashboardOverview | null
  platforms: OpsThroughputPlatformBreakdownItem[]
  histogram: OpsLatencyHistogramBucket[]
  errors: OpsErrorDistributionItem[]
}>({ overview: null, platforms: [], histogram: [], errors: [] })
let usageSequence = 0
let keysSequence = 0
let keysLoadedFor = ''

// ---------- Period ----------
const period = computed(() => {
  const config = RANGES[range.value]
  const today = startOfDay(anchor.value)
  const start = addDays(today, -(config.days - 1))
  return { ...config, start, end: addDays(today, 1), previousStart: addDays(start, -config.days) }
})

const dateParams = (start: Date, days: number) => ({
  start_date: localDateString(start),
  end_date: localDateString(addDays(start, days - 1)),
})

// The server groups by wall-clock labels. A DST change must not shift the
// following days' midnight and six-hour boundaries.
function periodSlots(start: Date, days: number, stepHours: number) {
  const slots: Date[] = []
  for (let day = 0; day < days; day++) {
    const midnight = addDays(start, day)
    for (let hour = 0; hour < 24; hour += stepHours) {
      const slot = new Date(midnight)
      slot.setHours(hour)
      if (slot.getHours() === hour) slots.push(slot)
    }
  }
  return slots
}

/** Slots up to the current moment; later ones would only draw a false drop to zero. */
const buckets = computed<TrendBucket[]>(() => {
  const { start, end, days, stepHours } = period.value
  const starts = periodSlots(start, days, stepHours).filter((slot) => slot <= anchor.value)
  return bucketTrend(trend.value, starts, end)
})

const previousBuckets = computed<TrendBucket[]>(() => {
  const { start, previousStart, days, stepHours } = period.value
  const starts = periodSlots(previousStart, days, stepHours)
  // Compare like with like: the same number of slots as the current period so far.
  return bucketTrend(previousTrend.value, starts, start).slice(0, buckets.value.length)
})

const totals = computed(() => sumBuckets(buckets.value))
const previousTotals = computed(() => sumBuckets(previousBuckets.value))

const periodLabel = computed(() => {
  const dates = new Intl.DateTimeFormat(locale.value, { month: 'short', day: 'numeric' })
  const end = dates.format(anchor.value)
  return range.value === 'today' ? end : `${dates.format(period.value.start)} – ${end}`
})
const updatedTime = computed(() => new Intl.DateTimeFormat(locale.value, {
  hour: 'numeric', minute: '2-digit', timeZoneName: 'short',
}).format(anchor.value))

// ---------- Tiles ----------
function delta(current: number, previous: number | null, goodWhenUp: boolean) {
  if (!showComparison.value || previous === null) return null
  const change = relativeChange(current, previous)
  if (change === null) return null
  const flat = Math.abs(change) < 0.005
  const up = change > 0
  return {
    up,
    tone: flat ? 'flat' : up === goodWhenUp ? 'good' : 'poor',
    text: `${up && !flat ? '+' : ''}${(change * 100).toFixed(1)}%`.replace('-', '−'),
  }
}

const kpis = computed(() => {
  const current = totals.value
  const previous = previousTotals.value
  const p95 = ops.value.overview?.duration?.p95_ms
  const perThousand = current.requests ? current.actual_cost * 1000 / current.requests : null
  const rows: Array<{
    key: string
    icon: IconName
    label: string
    value: number | null
    format: (value: number) => string
    detailLabel: string
    detailValue: string
    delta: ReturnType<typeof delta>
  }> = [
    {
      key: 'requests',
      icon: 'trendingUp',
      label: t('admin.viz.requests'),
      value: current.requests,
      format: formatCompact,
      detailLabel: t('admin.viz.dailyAvg'),
      detailValue: formatCompact(current.requests / period.value.days),
      delta: delta(current.requests, previous.requests, true),
    },
    {
      key: 'tokens',
      icon: 'cube',
      label: t('admin.viz.tokens'),
      value: current.total_tokens,
      format: formatCompact,
      detailLabel: t('admin.viz.perRequest'),
      detailValue: current.requests ? formatInt(current.total_tokens / current.requests) : '–',
      delta: delta(current.total_tokens, previous.total_tokens, true),
    },
    {
      key: 'cost',
      icon: 'dollar',
      label: t('admin.viz.cost'),
      value: current.actual_cost,
      format: formatMoney,
      detailLabel: t('admin.viz.perThousand'),
      detailValue: perThousand === null ? '–' : perThousand > 0 && perThousand < 0.01 ? '<$0.01' : formatMoney(perThousand),
      delta: delta(current.actual_cost, previous.actual_cost, false),
    },
    {
      key: 'latency',
      icon: 'clock',
      label: t('admin.viz.avgResponse'),
      value: averageDuration.value,
      format: formatDuration,
      detailLabel: 'p95',
      detailValue: p95 == null ? '–' : formatDuration(p95),
      delta: averageDuration.value === null ? null : delta(averageDuration.value, previousAverageDuration.value, false),
    },
  ]
  return rows
})

// ---------- Traffic ----------
const metricOf = (bucket: TrendBucket) => (
  metric.value === 'requests' ? bucket.requests : metric.value === 'tokens' ? bucket.total_tokens : bucket.actual_cost
)
const metricFormat = (value: number) => (
  metric.value === 'requests' ? formatInt(value) : metric.value === 'tokens' ? formatCompact(value) : formatMoney(value)
)

const traffic = computed(() => {
  const { stepHours } = period.value
  const tick = new Intl.DateTimeFormat(locale.value, stepHours < 6 ? { hour: 'numeric' } : { month: 'short', day: 'numeric' })
  const tip = new Intl.DateTimeFormat(locale.value, stepHours < 24
    ? { weekday: 'short', month: 'short', day: 'numeric', hour: 'numeric' }
    : { weekday: 'short', month: 'short', day: 'numeric' })
  return {
    labels: buckets.value.map((bucket) => tick.format(bucket.start)),
    tips: buckets.value.map((bucket) => tip.format(bucket.start)),
    values: buckets.value.map(metricOf),
    previous: previousBuckets.value.map(metricOf),
  }
})

const trafficSeries = computed<TrendSeries[]>(() => {
  const series: TrendSeries[] = [
    { name: t('admin.viz.thisPeriod'), color: 'var(--operator-accent-text)', values: traffic.value.values },
  ]
  if (showComparison.value && traffic.value.previous.length === traffic.value.values.length) {
    series.push({ name: t('admin.viz.previous'), color: 'var(--operator-series-muted)', values: traffic.value.previous, muted: true })
  }
  return series
})

const trafficTotal = computed(() => traffic.value.values.reduce((sum, value) => sum + value, 0))
const trafficPeak = computed(() => {
  const values = traffic.value.values
  if (!values.length || trafficTotal.value === 0) return null
  const index = values.indexOf(Math.max(...values))
  return { value: values[index], tip: traffic.value.tips[index] }
})

// ---------- Share ----------
const shareByProvider = computed(() => ops.value.platforms.length > 0)
const share = computed(() => {
  const rows = shareByProvider.value
    ? ops.value.platforms.map((item) => ({
      key: item.platform,
      name: providerName(item.platform),
      color: providerColor(item.platform),
      requests: item.request_count,
      tokens: item.token_consumed,
    }))
    : groups.value.map((group, index) => ({
      key: String(group.group_id),
      name: group.group_name,
      color: `var(--operator-series-${(index % 4) + 1})`,
      requests: group.requests,
      tokens: group.total_tokens,
    }))
  const total = rows.reduce((sum, row) => sum + row.requests, 0) || 1
  return rows
    .filter((row) => row.requests > 0)
    .sort((left, right) => right.requests - left.requests)
    .slice(0, shareByProvider.value ? rows.length : 4)
    .map((row) => ({ ...row, fraction: row.requests / total }))
})

// ---------- Top ----------
const topRows = computed(() => {
  const rows = topTab.value === 'models'
    ? models.value.map((model) => {
      const platform = providerOfModel(model.model)
      return {
        key: model.model,
        name: model.model,
        platform,
        color: platform ? providerColor(platform) : 'var(--operator-accent)',
        value: model.requests,
        detail: `${formatCompact(model.total_tokens)} ${t('admin.viz.tokens').toLowerCase()} · ${formatMoney(model.actual_cost)}`,
      }
    })
    : keyTotals.value.map((key) => ({
      key: key.id,
      name: key.name || `#${key.id}`,
      platform: '',
      color: 'var(--operator-accent)',
      value: key.tokens,
      detail: `${formatInt(key.requests)} ${t('admin.viz.requests').toLowerCase()}`,
    }))
  const sorted = rows.filter((row) => row.value > 0).sort((left, right) => right.value - left.value)
  // The API only returns the largest keys. Shares refer to the whole period.
  const total = topTab.value === 'keys' ? totals.value.total_tokens : totals.value.requests
  const max = sorted[0]?.value || 1
  return sorted.slice(0, TOP_ROWS).map((row) => ({
    ...row,
    fraction: total && row.value <= total ? row.value / total : null,
    width: (row.value / max) * 100,
  }))
})

const keyTotals = computed(() => {
  const byKey = new Map<number, { id: number; name: string; requests: number; tokens: number }>()
  for (const point of keyTrend.value) {
    const entry = byKey.get(point.api_key_id) ?? { id: point.api_key_id, name: point.key_name, requests: 0, tokens: 0 }
    entry.requests += point.requests
    entry.tokens += point.tokens
    byKey.set(point.api_key_id, entry)
  }
  return [...byKey.values()]
})

// ---------- Performance ----------
const performanceTabs = computed<PerformanceKey[]>(() => (ops.value.overview ? ['latency', 'errors', 'tokens'] : ['tokens']))
const performanceTab = computed<PerformanceKey>(() => (
  performanceChoice.value && performanceTabs.value.includes(performanceChoice.value)
    ? performanceChoice.value
    : performanceTabs.value[0]
))

const percentiles = computed(() => {
  const duration = ops.value.overview?.duration
  return ([['p50', duration?.p50_ms], ['p90', duration?.p90_ms], ['p95', duration?.p95_ms], ['p99', duration?.p99_ms]] as const)
    .map(([label, value]) => ({ label, text: value == null ? '–' : formatDuration(value) }))
})

const histogram = computed(() => ({
  labels: ops.value.histogram.map((bucket) => bucket.range),
  values: ops.value.histogram.map((bucket) => bucket.count),
}))

const errorRows = computed(() => {
  const rows = ops.value.errors.filter((item) => item.total > 0).sort((left, right) => right.total - left.total).slice(0, 5)
  const max = rows[0]?.total || 1
  return rows.map((item) => ({ code: item.status_code, total: item.total, width: (item.total / max) * 100 }))
})

// One whole split into parts: an ordinal ramp of the accent, not series hues.
const tokenTypes = computed(() => {
  const current = totals.value
  const parts = [
    { key: 'cacheRead', value: current.cache_read_tokens, alpha: 1 },
    { key: 'input', value: current.input_tokens, alpha: 0.72 },
    { key: 'output', value: current.output_tokens, alpha: 0.48 },
    { key: 'cacheWrite', value: current.cache_creation_tokens, alpha: 0.28 },
  ]
  const total = parts.reduce((sum, part) => sum + part.value, 0) || 1
  return parts.map((part) => ({
    key: part.key,
    name: t(`admin.viz.tokenTypes.${part.key}`),
    value: part.value,
    fraction: part.value / total,
    color: `rgb(var(--operator-accent-rgb) / ${part.alpha})`,
  }))
})

const cacheHitRate = computed(() => {
  const readable = totals.value.input_tokens + totals.value.cache_read_tokens
  return readable ? totals.value.cache_read_tokens / readable : 0
})

// ---------- Busy hours ----------
const heat = computed(() => {
  const today = startOfDay(anchor.value)
  const first = addDays(today, -6)
  const hours = bucketTrend(heatTrend.value, periodSlots(first, 7, 1), addDays(today, 1))
  const weekday = new Intl.DateTimeFormat(locale.value, { weekday: 'short' })
  const dayTitle = new Intl.DateTimeFormat(locale.value, { weekday: 'short', month: 'short', day: 'numeric' })
  const peakFormat = new Intl.DateTimeFormat(locale.value, { weekday: 'short', hour: 'numeric' })
  let peak: TrendBucket | null = null
  const rows = Array.from({ length: 7 }, (_, day) => {
    const date = addDays(first, day)
    const end = addDays(date, 1)
    const values = Array<number | null>(24).fill(null)
    for (const bucket of hours) {
      if (bucket.start < date || bucket.start >= end || bucket.start > anchor.value) continue
      values[bucket.start.getHours()] = bucket.requests
      if (bucket.requests > 0 && (!peak || bucket.requests > peak.requests)) peak = bucket
    }
    return { label: weekday.format(date), title: dayTitle.format(date), values }
  })
  const top = peak as TrendBucket | null
  return { rows, peak: top ? peakFormat.format(top.start) : '' }
})

// ---------- Loading ----------
async function loadOps(startTime: string, endTime: string) {
  if (!adminSettingsStore.opsMonitoringEnabled) return { overview: null, platforms: [], histogram: [], errors: [] }
  const params = { start_time: startTime, end_time: endTime }
  // Ops data is optional detail: any part that fails is left out, and the page still renders.
  const [overview, throughput, latency, errors] = await Promise.allSettled([
    adminAPI.ops.getDashboardOverview(params),
    adminAPI.ops.getThroughputTrend(params),
    adminAPI.ops.getLatencyHistogram(params),
    adminAPI.ops.getErrorDistribution(params),
  ])
  for (const result of [overview, throughput, latency, errors]) {
    if (result.status === 'rejected') console.error('Failed to load ops detail for Stats:', result.reason)
  }
  return {
    overview: overview.status === 'fulfilled' ? overview.value : null,
    platforms: throughput.status === 'fulfilled' ? throughput.value.by_platform ?? [] : [],
    histogram: latency.status === 'fulfilled' ? latency.value.buckets ?? [] : [],
    errors: errors.status === 'fulfilled' ? errors.value.items ?? [] : [],
  }
}

async function loadUsage() {
  const sequence = ++usageSequence
  keysSequence += 1
  keysLoadedFor = ''
  keysLoading.value = false
  keysError.value = false
  if (!loaded.value) keyTrend.value = []
  usageLoading.value = true
  usageError.value = false
  const now = new Date()
  const config = RANGES[range.value]
  const start = addDays(startOfDay(now), -(config.days - 1))
  const current = dateParams(start, config.days)
  const previous = dateParams(addDays(start, -config.days), config.days)
  const trendOnly = {
    granularity: config.granularity,
    include_stats: false,
    include_trend: true,
    include_model_stats: false,
    include_group_stats: false,
    include_users_trend: false,
  } as const
  try {
    // Only current usage is essential. The default range already includes
    // the hourly data used by the heat map.
    const [snapshot, usage, before, usageBefore, weekly, opsDetail] = await Promise.all([
      adminAPI.dashboard.getSnapshotV2({ ...current, ...trendOnly, include_model_stats: true, include_group_stats: true }),
      adminAPI.usage.getStats(current),
      compare.value ? adminAPI.dashboard.getSnapshotV2({ ...previous, ...trendOnly }).catch(() => null) : null,
      compare.value ? adminAPI.usage.getStats(previous).catch(() => null) : null,
      range.value === 'd7' ? null : adminAPI.dashboard.getSnapshotV2({
        ...dateParams(addDays(startOfDay(now), -6), 7), ...trendOnly, granularity: 'hour',
      }).catch(() => null),
      loadOps(start.toISOString(), addDays(startOfDay(now), 1).toISOString()),
    ])
    if (sequence !== usageSequence) return
    const generated = new Date(snapshot.generated_at)
    anchor.value = Number.isNaN(generated.getTime()) ? now : generated
    trend.value = snapshot.trend ?? []
    models.value = snapshot.models ?? []
    groups.value = snapshot.groups ?? []
    // The Go response omits empty trend arrays; only a failed fetch is unavailable.
    comparisonAvailable.value = before !== null
    previousTrend.value = before?.trend ?? []
    averageDuration.value = usage.total_requests ? usage.average_duration_ms : null
    previousAverageDuration.value = usageBefore?.total_requests ? usageBefore.average_duration_ms : null
    const hourly = range.value === 'd7' ? snapshot : weekly
    heatError.value = hourly === null
    heatTrend.value = hourly?.trend ?? []
    ops.value = opsDetail
    loaded.value = true
    if (topTab.value === 'keys') void loadKeys()
  } catch (error) {
    if (sequence !== usageSequence) return
    usageError.value = true
    console.error('Failed to load Stats usage:', error)
  } finally {
    if (sequence === usageSequence) usageLoading.value = false
  }
}

/** API-key totals load only when their tab is opened. */
async function loadKeys() {
  if (!loaded.value || keysLoading.value) return
  const params = dateParams(period.value.start, period.value.days)
  const cacheKey = `${params.start_date}:${params.end_date}`
  if (keysLoadedFor === cacheKey) return
  const sequence = ++keysSequence
  keysLoading.value = true
  keysError.value = false
  try {
    const response = await adminAPI.dashboard.getApiKeyUsageTrend({ ...params, granularity: 'day', limit: TOP_ROWS })
    if (sequence !== keysSequence) return
    keyTrend.value = response.trend ?? []
    keysLoadedFor = cacheKey
  } catch (error) {
    if (sequence !== keysSequence) return
    keyTrend.value = []
    keysError.value = true
    console.error('Failed to load API key usage:', error)
  } finally {
    if (sequence === keysSequence) keysLoading.value = false
  }
}

function setRange(next: RangeKey) {
  if (range.value === next) return
  loaded.value = false
  range.value = next
  void loadUsage()
}

function setView(next: StatsViewKey) {
  if (view.value === next) return
  void router.replace({ query: { ...route.query, view: next === 'capacity' ? 'capacity' : undefined } })
}

watch(topTab, (tab) => {
  if (tab === 'keys' && !usageLoading.value) void loadKeys()
})

watch(compare, (enabled) => {
  if (enabled && !comparisonAvailable.value && !usageLoading.value) void loadUsage()
})

// Deep links should only load data for the visible tab.
watch(view, (current) => {
  if (current === 'capacity' && !fleet.accounts.value.length && !fleet.loading.value) void fleet.load()
  if (current === 'usage' && !loaded.value && !usageLoading.value) void loadUsage()
}, { immediate: true })

onBeforeUnmount(() => {
  usageSequence += 1
  keysSequence += 1
})
</script>

<style scoped>
.stats-toolbar {
  padding: 0 0 0.875rem;
  margin: 0;
  border: 0;
  background: transparent;
  box-shadow: none;
}

.stats-period,
.stats-detail,
.stats-context,
.stats-note {
  font-size: 0.75rem;
  line-height: 1.125rem;
  font-variant-numeric: tabular-nums;
  color: var(--operator-muted-foreground);
}

.stats-period {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 0.125rem 0.75rem;
  padding-inline-end: 0.5rem;
}

.stats-period span,
.stats-detail b {
  color: var(--operator-foreground);
  font-weight: 500;
}

.stats-note {
  margin-bottom: 0.75rem;
  color: var(--operator-warning);
}

.stats-summary {
  gap: 0;
  padding-block: 0.875rem;
  border-block: 1px solid var(--operator-border);
}

.stats-summary .viz-kpi {
  min-width: 0;
  gap: 0.25rem;
  padding: 0.125rem 1.125rem;
  border-inline-start: 1px solid var(--operator-border);
  transform: none;
}

.stats-summary .viz-kpi:first-child {
  padding-inline-start: 0;
  border: 0;
}

.stats-summary .viz-kpi-row,
.stats-detail {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 0.125rem 0.5rem;
}

.stats-summary .viz-kpi-row {
  justify-content: flex-start;
}

.stats-summary .viz-kpi-value {
  letter-spacing: 0;
  overflow-wrap: anywhere;
  white-space: normal;
}

.stats-grow {
  flex: 1 1 auto;
}

.stats-compare {
  display: inline-flex;
  align-items: center;
  gap: 0.5rem;
  color: var(--operator-muted-foreground);
  font-size: 0.78rem;
  cursor: pointer;
  user-select: none;
}

.stats-fill {
  display: flex;
  flex-direction: column;
}

.stats-heat-scale {
  gap: 3px;
}

.stats-heat-scale i {
  width: 14px;
  height: 10px;
  border-radius: 2px;
}

.stats-table-wrap {
  max-height: 236px;
  overflow-y: auto;
}

.stats-table {
  width: 100%;
  border-collapse: collapse;
  font-size: 0.8125rem;
}

.stats-table th {
  position: sticky;
  top: 0;
  padding: 0.5rem 0.75rem;
  border-bottom: 1px solid var(--operator-border);
  background: var(--table-header-background);
  color: var(--operator-subtle-foreground);
  font-size: 0.75rem;
  font-weight: 500;
  text-align: left;
}

.stats-table td {
  padding: 0.5rem 0.75rem;
  border-bottom: 1px solid var(--operator-border);
  color: var(--operator-foreground);
}

.stats-table .is-number {
  font-variant-numeric: tabular-nums;
  text-align: right;
}

.stats-table .is-muted {
  color: var(--operator-subtle-foreground);
}

@media (max-width: 1100px) {
  .stats-summary {
    row-gap: 1rem;
  }

  .stats-summary .viz-kpi:nth-child(odd) {
    padding-inline-start: 0;
    border: 0;
  }
}

@media (max-width: 860px) {
  .stats-period {
    order: 1;
    width: 100%;
    justify-content: space-between;
    padding: 0;
  }
}

@media (max-width: 640px) {
  .stats-toolbar {
    gap: 0.5rem;
  }

  .stats-toolbar .viz-seg:nth-child(2) {
    order: 1;
    width: 100%;
  }

  .stats-toolbar .viz-seg:nth-child(2) button {
    flex: 1;
    padding-inline: 0.25rem;
  }

  .stats-summary .viz-kpi {
    padding-inline: 0.75rem 0;
  }

  .stats-summary .viz-kpi:nth-child(odd) {
    padding-inline-end: 0.5rem;
  }

  .stats-summary .viz-kpi-row {
    min-height: 1.625rem;
  }
}
</style>
