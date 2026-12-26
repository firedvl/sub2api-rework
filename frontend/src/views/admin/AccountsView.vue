<template>
  <AppLayout>
    <div class="ui-page operator-accounts-layout">
      <div class="ui-toolbar acct-toolbar" role="toolbar" :aria-label="t('admin.accountsUi.toolbar')">
        <AccountTableFilters
          v-model:searchQuery="params.search"
          :filters="params"
          :groups="groups"
          :show-status="accountView === 'technical'"
          :platforms="providerChips"
          :sort-value="accountView === 'capacity' ? fleetSortPreset : undefined"
          :sort-options="accountView === 'capacity' ? fleetSortOptions : undefined"
          @update:filters="(newFilters) => Object.assign(params, newFilters)"
          @update:sort="setCapacitySort"
          @change="debouncedReload"
          @update:searchQuery="debouncedReload"
        >
          <div
            v-if="accountView === 'capacity'"
            class="viz-seg acct-status-seg"
            role="group"
            :aria-label="t('admin.accountsUi.statusFilter')"
          >
            <button
              v-for="segment in statusSegments"
              :key="segment.value"
              type="button"
              :aria-pressed="operatorStatus === segment.value"
              :data-testid="`account-status-${segment.value}`"
              @click="setOperatorStatus(segment.value)"
            >
              <span v-if="segment.dot" class="ui-dot" :class="segment.dot"></span>
              {{ segment.label }}
              <span class="acct-seg-count">{{ segment.count }}</span>
            </button>
          </div>
        </AccountTableFilters>
        <span class="ui-grow"></span>
        <AccountTableActions
          :loading="loading || refreshing || autoRefreshFetching"
          @refresh="handleManualRefresh"
          @create="showCreate = true"
        >
          <template #before>
            <div
              class="viz-seg acct-view-tabs"
              role="tablist"
              :aria-label="t('admin.accounts.viewSwitcher')"
            >
              <button
                id="account-capacity-tab"
                ref="capacityViewTabRef"
                type="button"
                role="tab"
                :aria-selected="accountView === 'capacity'"
                aria-controls="account-capacity-panel"
                :aria-label="t('admin.accounts.capacityView')"
                :title="t('admin.accounts.capacityView')"
                :tabindex="accountView === 'capacity' ? 0 : -1"
                @click="setAccountView('capacity')"
                @keydown.right.prevent="setAccountView('technical', true)"
                @keydown.end.prevent="setAccountView('technical', true)"
              >
                <Icon name="chartBar" size="sm" />
              </button>
              <button
                id="account-technical-tab"
                ref="technicalViewTabRef"
                type="button"
                role="tab"
                :aria-selected="accountView === 'technical'"
                aria-controls="account-technical-panel"
                :aria-label="t('admin.accounts.technicalView')"
                :title="t('admin.accounts.technicalView')"
                :tabindex="accountView === 'technical' ? 0 : -1"
                @click="setAccountView('technical')"
                @keydown.left.prevent="setAccountView('capacity', true)"
                @keydown.home.prevent="setAccountView('capacity', true)"
              >
                <Icon name="grid" size="sm" />
              </button>
            </div>
          </template>
          <template #after>
            <!-- Auto refresh: countdown and interval menu, joined to the refresh button. -->
            <div class="relative" ref="autoRefreshDropdownRef">
              <button
                ref="autoRefreshTriggerRef"
                type="button"
                class="app-icon-button acct-auto-refresh"
                :class="{ 'is-on': autoRefreshEnabled }"
                :title="t('admin.accounts.autoRefresh')"
                :aria-label="autoRefreshEnabled
                  ? t('admin.accounts.autoRefreshCountdown', { seconds: autoRefreshCountdown })
                  : t('admin.accounts.autoRefresh')"
                :aria-expanded="showAutoRefreshDropdown"
                @click="
                  showAutoRefreshDropdown = !showAutoRefreshDropdown;
                  showAccountToolsDropdown = false
                "
              >
                <template v-if="autoRefreshEnabled">
                  <span class="acct-live-dot" aria-hidden="true"></span>
                  <span class="acct-countdown" data-test="auto-refresh-countdown">{{ autoRefreshCountdown }}s</span>
                </template>
                <Icon v-else name="chevronDown" size="xs" />
              </button>
              <Transition name="menu-pop">
                <div
                  v-if="showAutoRefreshDropdown"
                  class="operator-menu absolute right-0 z-50 mt-2 w-52 origin-top-right"
                >
                  <div class="p-1.5">
                    <button
                      type="button"
                      @click="setAutoRefreshEnabled(!autoRefreshEnabled)"
                      class="operator-menu-item flex w-full items-center justify-between rounded-md px-3 py-2 text-sm"
                      :aria-pressed="autoRefreshEnabled"
                    >
                      <span>{{ t('admin.accounts.enableAutoRefresh') }}</span>
                      <Icon v-if="autoRefreshEnabled" name="check" size="sm" class="operator-menu-check" />
                    </button>
                    <div class="operator-menu-divider my-1 border-t"></div>
                    <button
                      v-for="sec in autoRefreshIntervals"
                      :key="sec"
                      type="button"
                      @click="setAutoRefreshInterval(sec)"
                      class="operator-menu-item flex w-full items-center justify-between rounded-md px-3 py-2 text-sm"
                      :aria-pressed="autoRefreshIntervalSeconds === sec"
                    >
                      <span>{{ autoRefreshIntervalLabel(sec) }}</span>
                      <Icon v-if="autoRefreshIntervalSeconds === sec" name="check" size="sm" class="operator-menu-check" />
                    </button>
                  </div>
                </div>
              </Transition>
            </div>
          </template>
          <template #beforeCreate>
            <!-- More: data, bulk, tools, and (technical view) columns -->
            <div class="relative" ref="accountToolsDropdownRef">
              <button
                ref="accountToolsTriggerRef"
                type="button"
                class="btn btn-secondary acct-more-trigger"
                :title="t('admin.accounts.moreActions')"
                :aria-label="t('admin.accounts.moreActions')"
                :aria-expanded="showAccountToolsDropdown"
                @click="toggleAccountToolsDropdown"
              >
                <Icon name="more" size="sm" />
              </button>
              <Teleport to="body">
                <div
                  v-if="showAccountToolsDropdown"
                  class="account-tools-menu operator-menu menu-enter fixed z-[9999] origin-top-right overflow-hidden"
                  :style="accountToolsDropdownStyle"
                  @click.stop
                >
                  <div class="overflow-y-auto p-1.5" :style="{ maxHeight: `${accountToolsDropdownPosition.maxHeight}px` }">
                    <div class="account-tools-menu-label">{{ t('admin.accounts.dataActions') }}</div>
                    <button type="button" class="account-tools-menu-item operator-menu-item" @click="openSyncFromCrs">
                      <Icon name="sync" size="sm" class="account-tools-menu-icon" />
                      <span class="flex-1 text-left">{{ t('admin.accounts.syncFromCrs') }}</span>
                    </button>
                    <button type="button" class="account-tools-menu-item operator-menu-item" @click="openImportData">
                      <Icon name="upload" size="sm" class="account-tools-menu-icon" />
                      <span class="flex-1 text-left">{{ t('admin.accounts.dataImport') }}</span>
                    </button>
                    <button type="button" class="account-tools-menu-item operator-menu-item" @click="openExportDataDialogFromMenu">
                      <Icon name="download" size="sm" class="account-tools-menu-icon" />
                      <span class="flex-1 text-left">
                        {{ selIds.length ? t('admin.accounts.dataExportSelected') : t('admin.accounts.dataExport') }}
                      </span>
                      <span v-if="selIds.length" class="operator-menu-count rounded-full px-2 py-0.5 text-xs font-medium">
                        {{ selIds.length }}
                      </span>
                    </button>

                    <div class="operator-menu-divider my-1.5 border-t"></div>
                    <div class="account-tools-menu-label">{{ t('admin.accountsUi.bulk') }}</div>
                    <button
                      type="button"
                      class="account-tools-menu-item operator-menu-item"
                      :disabled="selectingAllResults || selectAllTargetCount === 0"
                      @click="selectAllFromMenu"
                    >
                      <Icon name="checkCircle" size="sm" class="account-tools-menu-icon" />
                      <span class="flex-1 text-left">{{ t('admin.accountsUi.selectAll') }}</span>
                      <span class="operator-menu-count rounded-full px-2 py-0.5 text-xs font-medium">{{ selectAllTargetCount }}</span>
                    </button>
                    <button type="button" class="account-tools-menu-item operator-menu-item" data-test="edit-filtered" @click="editFilteredFromMenu">
                      <Icon name="filter" size="sm" class="account-tools-menu-icon" />
                      <span class="flex-1 text-left">{{ t('admin.accountsUi.editFiltered') }}</span>
                    </button>
                    <button
                      type="button"
                      class="account-tools-menu-item operator-menu-item"
                      data-testid="edit-auto-warmup-eligible"
                      @click="editAutoWarmupFromMenu"
                    >
                      <Icon name="fire" size="sm" class="account-tools-menu-icon" />
                      <span class="flex-1 text-left">{{ t('admin.accounts.bulkEdit.editAllAutoWarmupEligible') }}</span>
                    </button>

                    <div class="operator-menu-divider my-1.5 border-t"></div>
                    <div class="account-tools-menu-label">{{ t('admin.accounts.toolActions') }}</div>
                    <button type="button" class="account-tools-menu-item operator-menu-item" @click="openErrorPassthrough">
                      <Icon name="shield" size="sm" class="account-tools-menu-icon" />
                      <span class="flex-1 text-left">{{ t('admin.errorPassthrough.title') }}</span>
                    </button>
                    <button type="button" class="account-tools-menu-item operator-menu-item" @click="openTLSFingerprintProfiles">
                      <Icon name="lock" size="sm" class="account-tools-menu-icon" />
                      <span class="flex-1 text-left">{{ t('admin.tlsFingerprintProfiles.title') }}</span>
                    </button>

                    <template v-if="accountView === 'technical'">
                      <div class="operator-menu-divider my-1.5 border-t"></div>
                      <div class="account-tools-menu-label">{{ t('admin.accounts.viewColumns') }}</div>
                      <button
                        v-for="col in toggleableColumns"
                        :key="col.key"
                        type="button"
                        @click="toggleColumn(col.key)"
                        class="operator-menu-item flex w-full items-center justify-between rounded-md px-3 py-1.5 text-sm transition-colors"
                        :aria-pressed="isColumnVisible(col.key)"
                      >
                        <span class="truncate">{{ col.label }}</span>
                        <Icon v-if="isColumnVisible(col.key)" name="check" size="sm" class="operator-menu-check" />
                      </button>
                    </template>
                  </div>
                </div>
              </Teleport>
            </div>
          </template>
        </AccountTableActions>
      </div>

      <Transition name="fade">
        <div v-if="hasPendingListSync" class="acct-pending" role="status">
          <Icon name="sync" size="sm" />
          <span class="flex-1">{{ t('admin.accounts.listPendingSyncHint') }}</span>
          <button type="button" class="btn btn-secondary btn-sm" @click="syncPendingListChanges">
            {{ t('admin.accounts.listPendingSyncAction') }}
          </button>
        </div>
      </Transition>

      <section
        v-show="accountView === 'capacity'"
        id="account-capacity-panel"
        class="ui-card acct-card"
        role="tabpanel"
        aria-labelledby="account-capacity-tab"
      >
        <AccountFleetTable
          :rows="visibleFleetRows"
          :sort="fleetSort"
          :selected="selectedSet"
          :loading="fleetLoading"
          :error="fleetError"
          :filtered="hasActiveFleetFilters"
          :today-loading="fleetTodayLoading"
          @open="openDrawer"
          @more="openMenu"
          @toggle="toggleSel"
          @toggle-visible="toggleVisibleFleet"
          @sort="handleFleetSort"
          @retry="loadFleetCapacity()"
          @reset-filters="resetFleetFilters"
          @create="showCreate = true"
        />
      </section>

      <section
        v-show="accountView === 'technical'"
        id="account-technical-panel"
        class="operator-account-technical-view"
        role="tabpanel"
        aria-labelledby="account-technical-tab"
      >
        <div class="operator-account-technical-shell">
        <div ref="accountTableRef" class="operator-account-table flex min-h-0 flex-1 flex-col overflow-hidden">
        <DataTable
          ref="dataTableRef"
          :columns="cols"
          :data="accounts"
          :loading="loading && (!refreshing || !accounts.length)"
          :aria-busy="loading || autoRefreshFetching"
          row-key="id"
          :server-side-sort="true"
          @sort="handleSort"
          default-sort-key="name"
          default-sort-order="asc"
          :sort-storage-key="ACCOUNT_SORT_STORAGE_KEY"
          :estimate-row-height="156"
          :overscan="5"
          :virtualize-threshold="50"
        >
          <template #header-select>
            <input
              type="checkbox"
              class="operator-checkbox h-4 w-4 cursor-pointer rounded border-gray-300 focus:ring-gray-500"
              :checked="allVisibleSelected"
              @click.stop
              @change="toggleSelectAllVisible($event)"
            />
          </template>
          <template #cell-select="{ row }">
            <input type="checkbox" :checked="isSelected(row.id)" @change="toggleSel(row.id)" class="operator-checkbox rounded border-gray-300 focus:ring-gray-500" />
          </template>
          <template #cell-id="{ value }">
            <span class="font-mono text-xs text-gray-500 dark:text-gray-400">#{{ value }}</span>
          </template>
          <template #cell-name="{ row, value }">
            <div class="flex flex-col">
              <HelpTooltip
                v-if="accountHomepageUrl(row)"
                :content="accountHomepageUrl(row)"
                width-class="w-max max-w-sm break-all"
                class="-ml-1 self-start"
              >
                <template #trigger>
                  <a
                    :href="accountHomepageUrl(row)"
                    target="_blank"
                    rel="noopener noreferrer"
                    class="border-b border-dotted border-gray-300 font-medium text-gray-900 dark:border-dark-600 dark:text-white"
                  >
                    {{ value }}
                  </a>
                </template>
              </HelpTooltip>
              <span v-else class="font-medium text-gray-900 dark:text-white">{{ value }}</span>
              <span
                v-if="accountDisplayEmail(row)"
                class="text-xs text-gray-500 dark:text-gray-400 truncate max-w-[200px]"
                :title="accountDisplayEmail(row) + (row.parent_chatgpt_account_id ? ' · ' + row.parent_chatgpt_account_id : '')"
              >
                {{ accountDisplayEmail(row) }}
              </span>
            </div>
          </template>
          <template #cell-notes="{ value }">
            <span v-if="value" :title="value" class="block max-w-xs truncate text-sm text-gray-600 dark:text-gray-300">{{ value }}</span>
            <span v-else class="text-sm text-gray-400 dark:text-dark-500">-</span>
          </template>
          <template #cell-platform_type="{ row }">
            <div class="flex min-w-0 flex-col gap-1">
              <div class="flex flex-wrap items-center gap-1">
                <PlatformTypeBadge :platform="row.platform" :type="row.type"
                  :auth-mode="getOpenAIAuthMode(row)"
                  :plan-type="getAccountPlanType(row)"
                  :privacy-mode="row.extra?.privacy_mode || row.parent_privacy_mode"
                  :subscription-expires-at="row.credentials?.subscription_expires_at || row.parent_subscription_expires_at" />
                <span
                  v-if="getAntigravityTierLabel(row)"
                  :class="['inline-block rounded px-1.5 py-0.5 text-[10px] font-medium', getAntigravityTierClass(row)]"
                >
                  {{ getAntigravityTierLabel(row) }}
                </span>
              </div>
              <div
                v-if="getOpenAICompactMeta(row)"
                :class="[
                  'inline-flex items-center gap-1.5 pl-0.5 text-[11px] font-medium leading-4',
                  getOpenAICompactMeta(row)?.className
                ]"
                :title="getOpenAICompactTitle(row)"
              >
                <span :class="['h-1.5 w-1.5 rounded-full', getOpenAICompactMeta(row)?.dotClass]" />
                <span>{{ getOpenAICompactMeta(row)?.label }}</span>
              </div>
            </div>
          </template>
          <template #cell-capacity="{ row }">
            <AccountCapacityCell :account="row" />
          </template>
          <template #cell-status="{ row }">
            <div class="flex flex-wrap items-center gap-1.5">
              <AccountStatusIndicator :account="row" @show-temp-unsched="handleShowTempUnsched" />
              <span
                v-if="isAutoWarmupConfigurable(row)"
                :class="[
                  'inline-flex rounded px-1.5 py-0.5 text-[10px] font-medium',
                  row.extra?.auto_warmup_enabled
                    ? 'bg-green-100 text-green-700 dark:bg-green-900/30 dark:text-green-300'
                    : 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-300'
                ]"
                data-testid="account-auto-warmup-status"
              >
                {{ t(row.extra?.auto_warmup_enabled ? 'admin.accounts.autoWarmup.on' : 'admin.accounts.autoWarmup.off') }}
              </span>
              <AutoWarmupStatus :account="row" :global-enabled="globalAutoWarmupEnabled" />
            </div>
          </template>
          <template #cell-schedulable="{ row }">
            <div class="flex items-center">
              <button
                role="switch"
                :aria-checked="row.schedulable"
                :aria-label="`${row.schedulable ? t('admin.accounts.schedulableEnabled') : t('admin.accounts.schedulableDisabled')}: ${row.name}`"
                :title="`${row.schedulable ? t('admin.accounts.schedulableEnabled') : t('admin.accounts.schedulableDisabled')}: ${row.name}`"
                :disabled="togglingSchedulable === row.id"
                class="operator-scheduling-switch relative inline-flex flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none disabled:cursor-not-allowed disabled:opacity-50"
                :class="row.schedulable ? 'is-enabled' : 'is-disabled'"
                @click="handleToggleSchedulable(row)"
              >
                <span class="pointer-events-none inline-block transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out" />
              </button>
            </div>
          </template>
          <template #cell-today_stats="{ row }">
            <AccountTodayStatsCell
              :stats="todayStatsByAccountId[String(row.id)] ?? null"
              :loading="todayStatsLoading"
              :error="todayStatsError"
            />
          </template>
          <template #cell-groups="{ row }">
            <AccountGroupsCell class="operator-account-routing-groups" :groups="accountGroupsForRow(row)" :max-display="4" />
          </template>
          <template #header-usage="{ column }">
            <div class="flex items-center">
              <span>{{ column.label }}</span>
              <HelpTooltip :content="t('admin.accounts.usageWindowsHint')" width-class="w-72" />
            </div>
          </template>
          <template #cell-usage="{ row }">
            <AccountUsageCell
              :account="row"
              :today-stats="todayStatsByAccountId[String(row.id)] ?? null"
              :today-stats-loading="todayStatsLoading"
              :batched-usage="usageBatchByAccountId[String(row.id)] ?? null"
              :query-error="capacityUsageQueryErrors[String(row.id)] ?? null"
              :batched-usage-error="usageBatchErrorByAccountId[String(row.id)] ?? null"
              :batched-usage-loading="usageBatchLoadingByAccountId[String(row.id)] === true"
              :request-batched-usage="queueBatchedUsage"
              @account-updated="handleAccountUpdated"
              @usage-loaded="handleAccountUsageLoaded(row.id, $event)"
              @usage-query-error="handleUsageQueryError(row.id, $event)"
            />
          </template>
          <template #cell-proxy="{ row }">
            <div class="flex flex-col gap-1">
              <div v-if="row.proxy" class="flex items-center gap-2">
                <span class="text-sm text-gray-700 dark:text-gray-300">{{ row.proxy.name }}</span>
                <span v-if="row.proxy.country_code" class="text-xs text-gray-500 dark:text-gray-400">
                  ({{ row.proxy.country_code }})
                </span>
              </div>
              <span v-else class="text-sm text-gray-400 dark:text-dark-500">-</span>
              <div v-if="row.proxy && row.proxy.expires_at" class="flex items-center gap-2 text-xs">
                <span class="text-gray-600 dark:text-gray-300">{{ formatDateTime(row.proxy.expires_at) }}</span>
                <span :class="proxyExpiryBadge(row.proxy)">{{ proxyExpiryText(row.proxy) }}</span>
              </div>
              <div v-if="row.proxy_fallback_origin_id" class="flex items-center gap-1">
                <span class="inline-flex items-center px-1.5 py-0.5 rounded text-xs font-medium bg-yellow-100 text-yellow-800 dark:bg-yellow-900 dark:text-yellow-200" :title="t('admin.accounts.fallbackActiveTip', { origin: row.proxy_fallback_origin_name })">
                  {{ t('admin.accounts.fallbackActive') }}
                </span>
                <button class="text-xs px-1.5 py-0.5 rounded border border-gray-300 dark:border-dark-600 text-gray-600 dark:text-gray-300 hover:bg-gray-100 dark:hover:bg-dark-700" @click="onRevertFallback(row)">{{ t('admin.accounts.revertProxy') }}</button>
              </div>
            </div>
          </template>
          <template #cell-rate_multiplier="{ row }">
            <span class="inline-flex items-center gap-1 text-sm font-mono text-gray-700 dark:text-gray-300">
              <span>{{ formatMultiplier(row.rate_multiplier ?? 1) }}x</span>
              <span
                v-if="row.extra?.upstream_billing_rate_sync_enabled === true"
                class="inline-flex cursor-help text-emerald-600 dark:text-emerald-400"
                :aria-label="t('admin.accounts.upstreamBilling.syncedRateTooltip')"
                :title="t('admin.accounts.upstreamBilling.syncedRateTooltip')"
                data-testid="account-rate-sync-indicator"
              >
                <Icon name="sync" size="xs" />
              </span>
            </span>
          </template>
          <template #header-upstream_billing_rate="{ column }">
            <div class="flex items-center gap-1">
              <span>{{ column.label }}</span>
              <span @click.stop>
                <HelpTooltip :content="t('admin.accounts.upstreamBilling.trustWarning')" width-class="w-80" />
              </span>
            </div>
          </template>
          <template #cell-upstream_billing_rate="{ row }">
            <UpstreamBillingRateCell
              :account="row"
              :global-probe-enabled="upstreamBillingProbeGloballyEnabled"
              :now="upstreamBillingNow"
              :probing="probingUpstreamBilling.has(row.id)"
              @probe="handleProbeUpstreamBilling(row)"
            />
          </template>
          <template #cell-reset_5h_at="{ row }">
            <span class="text-sm text-gray-500 dark:text-dark-400">{{ formatQuotaReset(row.extra?.codex_5h_reset_at) }}</span>
          </template>
          <template #cell-reset_7d_at="{ row }">
            <span class="text-sm text-gray-500 dark:text-dark-400">{{ formatQuotaReset(row.extra?.codex_7d_reset_at) }}</span>
          </template>
          <template #cell-priority="{ row }">
            <AccountPriorityCell :account="row" @updated="handleAccountUpdated" @error="(message: string) => appStore.showError(message)" />
          </template>
          <template #header-scheduler_score="{ column }">
            <div class="flex items-center">
              <span>{{ column.label }}</span>
              <HelpTooltip :content="t('admin.accounts.schedulerScore.hint')" width-class="w-80" />
            </div>
          </template>
          <template #cell-scheduler_score="{ row }">
            <div v-if="getSchedulerScoreRows(row).length" class="flex min-w-[7rem] flex-col gap-0.5 font-mono text-[11px] leading-4">
              <div
                v-for="score in getSchedulerScoreRows(row)"
                :key="String(score.group_id)"
                class="flex items-center gap-1 whitespace-nowrap text-gray-700 dark:text-gray-300"
                :title="`${formatSchedulerScoreGroup(score)} / ${formatSchedulerScore(score.base_score)} / ${formatStickySchedulerScore(score)}`"
              >
                <span class="max-w-[4.75rem] truncate text-gray-500 dark:text-dark-400">{{ formatSchedulerScoreGroup(score) }}</span>
                <span class="text-gray-300 dark:text-gray-600">/</span>
                <span>{{ formatSchedulerScore(score.base_score) }}</span>
                <span class="text-gray-300 dark:text-gray-600">/</span>
                <span class="text-gray-900 dark:text-gray-100">{{ formatStickySchedulerScore(score) }}</span>
              </div>
            </div>
            <span v-else class="text-sm text-gray-400 dark:text-dark-500">-</span>
          </template>
          <template #cell-last_used_at="{ value }">
            <span class="text-sm text-gray-500 dark:text-dark-400">{{ formatRelativeTime(value) }}</span>
          </template>
          <template #cell-created_at="{ value }">
            <span class="text-sm text-gray-500 dark:text-dark-400">{{ formatDateTime(value) }}</span>
          </template>
          <template #cell-expires_at="{ row, value }">
            <div class="flex flex-col items-start gap-1">
              <span class="text-sm text-gray-500 dark:text-dark-400">{{ formatExpiresAt(value) }}</span>
              <div v-if="isExpired(value) || (row.auto_pause_on_expired && value)" class="flex items-center gap-1">
                <span
                  v-if="isExpired(value)"
                  class="inline-flex items-center rounded-md bg-amber-100 px-2 py-0.5 text-xs font-medium text-amber-700 dark:bg-amber-900/30 dark:text-amber-300"
                >
                  {{ t('admin.accounts.expired') }}
                </span>
                <span
                  v-if="row.auto_pause_on_expired && value"
                  class="inline-flex items-center rounded-md bg-emerald-100 px-2 py-0.5 text-xs font-medium text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300"
                >
                  {{ t('admin.accounts.autoPauseOnExpired') }}
                </span>
              </div>
            </div>
          </template>
          <template #cell-actions="{ row }">
            <div class="flex items-center gap-0.5">
              <button type="button" @click="handleEdit(row)" class="operator-table-row-action" :title="t('common.edit')">
                <Icon name="edit" size="sm" />
                <span class="sr-only">{{ t('common.edit') }}</span>
              </button>
              <button type="button" @click="handleDelete(row)" class="operator-table-row-action is-danger" :title="t('common.delete')">
                <Icon name="trash" size="sm" />
                <span class="sr-only">{{ t('common.delete') }}</span>
              </button>
              <button type="button" @click="openMenu(row, $event)" class="operator-table-row-action" :title="t('common.more')">
                <Icon name="more" size="sm" />
                <span class="sr-only">{{ t('common.more') }}</span>
              </button>
            </div>
          </template>
          <template #empty>
            <EmptyState
              :title="t('admin.accounts.noAccountsYet')"
              :description="t('admin.accounts.createFirstAccount')"
              :action-text="t('admin.accounts.createAccount')"
              @action="showCreate = true"
            />
          </template>
        </DataTable>
        </div>
        <Pagination v-if="pagination.total > 0" class="operator-account-pagination" :page="pagination.page" :total="pagination.total" :page-size="pagination.page_size" @update:page="handlePageChange" @update:pageSize="handlePageSizeChange" />
        </div>
      </section>
    </div>
    <AccountBulkActionsBar
      :selected-ids="selIds"
      :total-results="accountView === 'capacity' ? visibleFleetRows.length : pagination.total"
      :selecting-all="selectingAllResults"
      :all-results-selected="allResultsSelected"
      :page-selectable="accountView === 'technical'"
      @delete="handleBulkDelete"
      @reset-status="handleBulkResetStatus"
      @refresh-token="handleBulkRefreshToken"
      @probe-upstream-billing="handleBulkProbeUpstreamBilling"
      @edit-selected="openBulkEditSelected"
      @clear="clearSelection"
      @select-page="selectPage"
      @select-all-results="selectAllFromBar"
      @toggle-schedulable="handleBulkToggleSchedulable"
    />
    <AccountDetailDrawer
      :open="drawerAccountId !== null"
      :row="drawerRow"
      :groups="groups"
      :global-auto-warmup-enabled="globalAutoWarmupEnabled"
      :toggling-schedulable="drawerRow !== null && togglingSchedulable === drawerRow.account.id"
      :usage-loading="drawerRow !== null && usageBatchLoadingByAccountId[String(drawerRow.account.id)] === true"
      @close="closeDrawer"
      @test="drawerActions.test"
      @reauth="drawerActions.reauth"
      @edit="drawerActions.edit"
      @stats="drawerActions.stats"
      @temp-unsched="drawerActions.tempUnsched"
      @more="drawerActions.more"
      @refresh-usage="drawerActions.refreshUsage"
      @toggle-schedulable="drawerActions.toggleSchedulable"
      @revert-fallback="drawerActions.revertFallback"
    />
    <CreateAccountModal v-if="showCreate" :show="showCreate" :proxies="proxies" :groups="groups" @close="showCreate = false" @created="reload" />
    <EditAccountModal v-if="showEdit" :show="showEdit" :account="edAcc" :proxies="proxies" :groups="groups" :global-auto-warmup-enabled="globalAutoWarmupEnabled" @close="showEdit = false" @updated="handleAccountUpdated" />
    <ReAuthAccountModal :show="showReAuth" :account="reAuthAcc" @close="closeReAuthModal" @reauthorized="handleAccountUpdated" />
    <AccountTestModal :show="showTest" :account="testingAcc" @close="closeTestModal" />
    <AccountStatsModal :show="showStats" :account="statsAcc" @close="closeStatsModal" />
    <ScheduledTestsPanel :show="showSchedulePanel" :account-id="scheduleAcc?.id ?? null" :model-options="scheduleModelOptions" @close="closeSchedulePanel" />
    <AccountActionMenu :show="menu.show" :account="menu.acc" :position="menu.pos" @close="menu.show = false" @test="menuActions.test" @stats="menuActions.stats" @schedule="menuActions.schedule" @duplicate="handleDuplicateAccount" @reauth="menuActions.reauth" @refresh-token="handleRefresh" @recover-state="handleRecoverState" @reset-quota="handleResetQuota" @set-privacy="handleSetPrivacy" @create-spark-shadow="menuActions.createSparkShadow" @delete="menuActions.delete" />
    <SyncFromCrsModal :show="showSync" @close="showSync = false" @synced="reload" />
    <ImportDataModal
      :show="showImportData"
      :proxies="proxies"
      :groups="groups"
      @close="closeImportData"
      @imported="handleDataImported"
    />
    <BulkEditAccountModal
      v-if="showBulkEdit"
      :show="showBulkEdit"
      :account-ids="selIds"
      :selected-platforms="selPlatforms"
      :selected-types="selTypes"
      :target="bulkEditTarget ?? undefined"
      :global-auto-warmup-enabled="globalAutoWarmupEnabled"
      :proxies="proxies"
      :groups="groups"
      @close="showBulkEdit = false"
      @updated="handleBulkUpdated"
    />
    <TempUnschedStatusModal :show="showTempUnsched" :account="tempUnschedAcc" @close="showTempUnsched = false" @reset="handleTempUnschedReset" />
    <ConfirmDialog :show="showDeleteDialog" :title="t('admin.accounts.deleteAccount')" :message="t('admin.accounts.deleteConfirm', { name: deletingAcc?.name })" :confirm-text="t('common.delete')" :cancel-text="t('common.cancel')" :danger="true" @confirm="confirmDelete" @cancel="showDeleteDialog = false" />
    <ConfirmDialog :show="showCreateShadowDialog" :title="t('admin.accounts.createSparkShadow')" :message="t('admin.accounts.createSparkShadowConfirm', { name: creatingShadowAcc?.name })" @confirm="confirmCreateSparkShadow" @cancel="showCreateShadowDialog = false" />
    <ConfirmDialog :show="showExportDataDialog" :title="t('admin.accounts.dataExport')" :message="t('admin.accounts.dataExportConfirmMessage')" :confirm-text="t('admin.accounts.dataExportConfirm')" :cancel-text="t('common.cancel')" @confirm="handleExportData" @cancel="showExportDataDialog = false">
      <label class="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
        <input type="checkbox" class="operator-checkbox h-4 w-4 rounded border-gray-300 focus:ring-gray-500" v-model="includeProxyOnExport" />
        <span>{{ t('admin.accounts.dataExportIncludeProxies') }}</span>
      </label>
    </ConfirmDialog>
    <ErrorPassthroughRulesModal :show="showErrorPassthrough" @close="showErrorPassthrough = false" />
    <TLSFingerprintProfilesModal :show="showTLSFingerprintProfiles" @close="showTLSFingerprintProfiles = false" />
    <TotpStepUpDialog :controller="accountExportStepUp" />
  </AppLayout>
</template>

<script setup lang="ts">
import { ref, reactive, computed, defineAsyncComponent, inject, nextTick, onMounted, onUnmounted, toRaw, watch, type AsyncComponentLoader, type Component, type Ref } from 'vue'
import { useIntervalFn } from '@vueuse/core'
import { useI18n } from 'vue-i18n'
import { routeLocationKey, routerKey } from 'vue-router'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { adminAPI } from '@/api/admin'
import { useTableLoader } from '@/composables/useTableLoader'
import { useSwipeSelect, type SwipeSelectVirtualContext } from '@/composables/useSwipeSelect'
import { useTableSelection } from '@/composables/useTableSelection'
import { useStepUp, isStepUpBlocked, isStepUpCancelled, stepUpBlockReason } from '@/composables/useStepUp'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import DataTable from '@/components/common/DataTable.vue'
import EmptyState from '@/components/common/EmptyState.vue'
import HelpTooltip from '@/components/common/HelpTooltip.vue'
import Pagination from '@/components/common/Pagination.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import SyncFromCrsModal from '@/components/account/SyncFromCrsModal.vue'
import TempUnschedStatusModal from '@/components/account/TempUnschedStatusModal.vue'
import AccountTableActions from '@/components/admin/account/AccountTableActions.vue'
import AccountTableFilters from '@/components/admin/account/AccountTableFilters.vue'
import AccountBulkActionsBar from '@/components/admin/account/AccountBulkActionsBar.vue'
import AccountActionMenu from '@/components/admin/account/AccountActionMenu.vue'
import ImportDataModal from '@/components/admin/account/ImportDataModal.vue'
import ReAuthAccountModal from '@/components/admin/account/ReAuthAccountModal.vue'
import AccountTestModal from '@/components/admin/account/AccountTestModal.vue'
import AccountStatsModal from '@/components/admin/account/AccountStatsModal.vue'
import ScheduledTestsPanel from '@/components/admin/account/ScheduledTestsPanel.vue'
import type { SelectOption } from '@/components/common/Select.vue'
import AccountStatusIndicator from '@/components/account/AccountStatusIndicator.vue'
import AccountUsageCell from '@/components/account/AccountUsageCell.vue'
import AccountTodayStatsCell from '@/components/account/AccountTodayStatsCell.vue'
import AccountGroupsCell from '@/components/account/AccountGroupsCell.vue'
import AccountCapacityCell from '@/components/account/AccountCapacityCell.vue'
import AccountFleetTable from '@/components/admin/account/AccountFleetTable.vue'
import AccountDetailDrawer from '@/components/admin/account/AccountDetailDrawer.vue'
import { OPERATOR_STATUSES, PLATFORM_ORDER, STATUS_DOT, buildFleetRow, providerLabel, sortFleetRows, type FleetSort, type FleetSortKey } from '@/components/admin/account/accountFleet'
import UpstreamBillingRateCell from '@/components/account/UpstreamBillingRateCell.vue'
import AccountPriorityCell from '@/components/account/AccountPriorityCell.vue'
import PlatformTypeBadge from '@/components/common/PlatformTypeBadge.vue'
import Icon from '@/components/icons/Icon.vue'
import ErrorPassthroughRulesModal from '@/components/admin/ErrorPassthroughRulesModal.vue'
import TLSFingerprintProfilesModal from '@/components/admin/TLSFingerprintProfilesModal.vue'
import { fetchAllAccountIds } from '@/utils/accountSelection'
import { buildGrokUsageRefreshKey, buildOpenAIUsageRefreshKey, mergeClaudeUsageObservations } from '@/utils/accountUsageRefresh'
import { supportsBatchAccountUsage, type OperatorAccountStatus } from '@/utils/operatorCapacity'
import { formatDateTime, formatRelativeTime } from '@/utils/format'
import { proxyExpiryBadgeClass, proxyExpiryLabelKey } from '@/utils/proxyExpiry'
import { extractApiErrorMessage } from '@/utils/apiError'
import { sanitizeUrl } from '@/utils/url'
import { getFloatingPanelPosition } from '@/utils/floatingPanel'
import { formatMultiplier } from '@/utils/formatters'
import { isAutoWarmupConfigurable } from '@/utils/autoWarmup'
import AutoWarmupStatus from '@/components/account/AutoWarmupStatus.vue'
import type { Account, AccountListItem, AccountPlatform, AccountSchedulerGroupScore, AccountType, AccountUsageInfo, Proxy as AccountProxy, AdminGroup, WindowStats, ClaudeModel, UpstreamBillingProbeSnapshot } from '@/types'

const { t } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()
const route = inject(routeLocationKey, null)
const router = inject(routerKey, null)
const firstQueryValue = (value: unknown) => (Array.isArray(value) ? value[0] : value)

type AccountView = 'capacity' | 'technical'
const routeAccountView = firstQueryValue(route?.query.view)
const accountView = ref<AccountView>(routeAccountView === 'technical' ? 'technical' : 'capacity')
const routeAutoWarmup = firstQueryValue(route?.query.auto_warmup)
type CapacitySort = 'capacity' | 'name' | 'status'
const routeOperatorStatus = firstQueryValue(route?.query.operator_status)
const operatorStatus = ref<OperatorAccountStatus | 'all'>(
  ['active', 'limited', 'error', 'disabled'].includes(String(routeOperatorStatus))
    ? routeOperatorStatus as OperatorAccountStatus
    : 'all'
)
const routeSearch = firstQueryValue(route?.query.search)
const fleetSort = reactive<FleetSort>({ key: 'capacity', dir: 1 })
const CAPACITY_SORTS: CapacitySort[] = ['capacity', 'status', 'name']
const fleetSortPreset = computed(() => (
  (CAPACITY_SORTS as string[]).includes(fleetSort.key) ? fleetSort.key : undefined
))
const fleetSortOptions = computed<SelectOption[]>(() => [
  { value: 'capacity', label: t('admin.accountsUi.sortCapacity') },
  { value: 'status', label: t('admin.accountsUi.sortStatus') },
  { value: 'name', label: t('admin.accountsUi.sortName') },
])
const setOperatorStatus = (value: string | number | boolean | null) => {
  operatorStatus.value = String(value) as OperatorAccountStatus | 'all'
}
const setCapacitySort = (value: string | number | boolean | null) => {
  if (!(CAPACITY_SORTS as unknown[]).includes(value)) return
  fleetSort.key = value as CapacitySort
  fleetSort.dir = 1
}
// Header sorts toggle direction; counts and recency start with the largest first.
const handleFleetSort = (key: FleetSortKey) => {
  if (fleetSort.key === key) {
    fleetSort.dir = fleetSort.dir === 1 ? -1 : 1
    return
  }
  fleetSort.key = key
  fleetSort.dir = key === 'today' || key === 'last_used' ? -1 : 1
}
const capacityViewTabRef = ref<HTMLButtonElement | null>(null)
const technicalViewTabRef = ref<HTMLButtonElement | null>(null)
const setAccountView = (view: AccountView, focus = false) => {
  accountView.value = view
  if (view === 'capacity' && params.status) {
    params.status = ''
    debouncedReload()
  }
  if (!focus) return
  nextTick(() => {
    (view === 'capacity' ? capacityViewTabRef.value : technicalViewTabRef.value)?.focus()
  })
}

const proxies = ref<AccountProxy[]>([])
const groups = ref<AdminGroup[]>([])
const groupsByID = computed(() => new Map(groups.value.map(group => [group.id, group])))
const accountGroupsForRow = (account: Pick<AccountListItem, 'group_ids'>): AdminGroup[] =>
  (account.group_ids ?? [])
    .map(id => groupsByID.value.get(id))
    .filter((group): group is AdminGroup => Boolean(group))
const accountTableRef = ref<HTMLElement | null>(null)
const dataTableRef = ref<InstanceType<typeof DataTable> | null>(null)
type AccountBulkEditTarget =
  | {
      mode: 'selected'
      accountIds: number[]
      selectedPlatforms: AccountPlatform[]
      selectedTypes: AccountType[]
    }
  | {
      mode: 'filtered'
      filters: {
        platform?: string
        type?: string
        status?: string
        group?: string
        search?: string
        privacy_mode?: string
        auto_warmup?: string
        sort_by?: string
        sort_order?: AccountSortOrder
      }
      previewCount: number
      selectedPlatforms: AccountPlatform[]
      selectedTypes: AccountType[]
    }
// Selection can come from the paginated table or the full fleet table.
const selectedAccounts = computed(() => {
  const byId = new Map<number, AccountListItem>()
  for (const account of [...fleetAccounts.value, ...accounts.value]) {
    if (isSelected(account.id)) byId.set(account.id, account)
  }
  return [...byId.values()]
})
const selPlatforms = computed<AccountPlatform[]>(() => [...new Set(selectedAccounts.value.map(a => a.platform))])
const selTypes = computed<AccountType[]>(() => [...new Set(selectedAccounts.value.map(a => a.type))])
const showCreate = ref(false)
const showEdit = ref(false)
const showSync = ref(false)
const showImportData = ref(false)
const showExportDataDialog = ref(false)
const includeProxyOnExport = ref(true)
const showBulkEdit = ref(false)

// Keep the large account editors off the list's initial request path.
function accountEditor<T extends Component>(open: Ref<boolean>, loader: AsyncComponentLoader<T>) {
  return defineAsyncComponent({
    loader,
    onError(error, _retry, fail) {
      open.value = false
      appStore.showError(t('admin.accounts.editorLoadFailed'))
      console.error('Failed to load account editor:', error)
      fail()
    },
  })
}
const CreateAccountModal = accountEditor(showCreate, () => import('@/components/account/CreateAccountModal.vue'))
const EditAccountModal = accountEditor(showEdit, () => import('@/components/account/EditAccountModal.vue'))
const BulkEditAccountModal = accountEditor(showBulkEdit, () => import('@/components/account/BulkEditAccountModal.vue'))

const bulkEditTarget = ref<AccountBulkEditTarget | null>(null)
const showTempUnsched = ref(false)
const showDeleteDialog = ref(false)
const showCreateShadowDialog = ref(false)
const showReAuth = ref(false)
const showTest = ref(false)
const showStats = ref(false)
const showErrorPassthrough = ref(false)
const showTLSFingerprintProfiles = ref(false)
const edAcc = ref<Account | null>(null)
const tempUnschedAcc = ref<Account | null>(null)
const deletingAcc = ref<Account | null>(null)
const creatingShadowAcc = ref<Account | null>(null)
const reAuthAcc = ref<Account | null>(null)
const testingAcc = ref<Account | null>(null)
const statsAcc = ref<Account | null>(null)
const showSchedulePanel = ref(false)
const scheduleAcc = ref<Account | null>(null)
const scheduleModelOptions = ref<SelectOption[]>([])
const togglingSchedulable = ref<number | null>(null)
const menu = reactive<{show:boolean, acc:Account|null, pos:{top:number, left:number}|null}>({ show: false, acc: null, pos: null })
const menuTrigger = ref<HTMLElement | null>(null)
let menuTriggerRect: DOMRect | null = null
const exportingData = ref(false)
const probingUpstreamBilling = reactive(new Set<number>())
const upstreamBillingProbeGloballyEnabled = ref<boolean | undefined>(undefined)
const globalAutoWarmupEnabled = ref<boolean | undefined>(undefined)
const upstreamBillingNow = ref(Date.now())
const upstreamBillingRateETag = ref<string | null>(null)
const upstreamBillingRateRefreshing = ref(false)
let upstreamBillingRateAbortController: AbortController | null = null
useIntervalFn(() => { upstreamBillingNow.value = Date.now() }, 60_000)

// Account tools dropdown
const showAccountToolsDropdown = ref(false)
const accountToolsDropdownRef = ref<HTMLElement | null>(null)
const accountToolsTriggerRef = ref<HTMLElement | null>(null)
const accountToolsDropdownPosition = reactive({
  top: null as number | null,
  bottom: null as number | null,
  left: 16,
  width: 320,
  maxHeight: 0
})
const accountToolsDropdownStyle = computed(() => ({
  top: accountToolsDropdownPosition.top == null ? 'auto' : `${accountToolsDropdownPosition.top}px`,
  bottom: accountToolsDropdownPosition.bottom == null ? 'auto' : `${accountToolsDropdownPosition.bottom}px`,
  left: `${accountToolsDropdownPosition.left}px`,
  width: `${accountToolsDropdownPosition.width}px`
}))
const hiddenColumns = reactive<Set<string>>(new Set())
const DEFAULT_HIDDEN_COLUMNS = ['today_stats', 'proxy', 'notes', 'scheduler_score', 'rate_multiplier']
const HIDDEN_COLUMNS_KEY = 'account-hidden-columns'
// One-time migration: hide scheduler score for existing admins too, because showing it opt-ins to heavy backend scoring.
const HIDDEN_COLUMNS_VERSION_KEY = 'account-hidden-columns-version'
const HIDDEN_COLUMNS_CURRENT_VERSION = 'scheduler-score-hidden-by-default'

// Sorting settings
const ACCOUNT_SORT_STORAGE_KEY = 'account-table-sort'
type AccountSortOrder = 'asc' | 'desc'
type AccountSortState = {
  sort_by: string
  sort_order: AccountSortOrder
}
const ACCOUNT_SORTABLE_KEYS = new Set([
  'id',
  'name',
  'status',
  'schedulable',
  'priority',
  'rate_multiplier',
  'upstream_billing_rate',
  'reset_5h_at',
  'reset_7d_at',
  'last_used_at',
  'created_at',
  'expires_at'
])
const loadInitialAccountSortState = (): AccountSortState => {
  const fallback: AccountSortState = { sort_by: 'name', sort_order: 'asc' }
  try {
    const raw = localStorage.getItem(ACCOUNT_SORT_STORAGE_KEY)
    if (!raw) return fallback
    const parsed = JSON.parse(raw) as { key?: string; order?: string }
    const key = typeof parsed.key === 'string' ? parsed.key : ''
    if (!ACCOUNT_SORTABLE_KEYS.has(key)) return fallback
    return {
      sort_by: key,
      sort_order: parsed.order === 'desc' ? 'desc' : 'asc'
    }
  } catch {
    return fallback
  }
}
const sortState = reactive<AccountSortState>(loadInitialAccountSortState())

// Auto refresh settings
const showAutoRefreshDropdown = ref(false)
const autoRefreshDropdownRef = ref<HTMLElement | null>(null)
const autoRefreshTriggerRef = ref<HTMLElement | null>(null)
const AUTO_REFRESH_STORAGE_KEY = 'account-auto-refresh'
const autoRefreshIntervals = [5, 10, 15, 30] as const
const autoRefreshEnabled = ref(false)
const autoRefreshIntervalSeconds = ref<(typeof autoRefreshIntervals)[number]>(30)
const autoRefreshCountdown = ref(0)
const autoRefreshETag = ref<string | null>(null)
const autoRefreshFetching = ref(false)
let autoRefreshController: AbortController | null = null
let disposed = false
const autoRefreshLastAttemptAt = ref(Date.now())
const refreshing = ref(false)
const AUTO_REFRESH_SILENT_WINDOW_MS = 15000
const autoRefreshSilentUntil = ref(0)
const hasPendingListSync = ref(false)
const todayStatsByAccountId = ref<Record<string, WindowStats>>({})
const todayStatsLoading = ref(false)
const todayStatsError = ref<string | null>(null)
const todayStatsReqSeq = ref(0)
const pendingTodayStatsRefresh = ref(false)
const pendingFleetRefresh = ref(false)

const usageBatchByAccountId = ref<Record<string, AccountUsageInfo | null>>({})
const usageBatchErrorByAccountId = ref<Record<string, string | null>>({})
const usageBatchLoadingByAccountId = ref<Record<string, boolean>>({})
const usageBatchRequestTokenByAccountId = ref<Record<string, number>>({})
const usageBatchCache = new Map<number, { data: AccountUsageInfo; ts: number }>()
const USAGE_BATCH_CACHE_TTL = 5 * 60 * 1000
const pendingUsageBatchIds = new Set<number>()
let usageBatchFlushTimer: ReturnType<typeof setTimeout> | null = null
let queuedUsageBatchForce = false
let usageBatchRequestToken = 0
const fleetAccounts = ref<Account[]>([])
const fleetLoading = ref(false)
const fleetError = ref(false)
const fleetLoadedOnce = ref(false)
let fleetLoadSeq = 0

const buildDefaultTodayStats = (): WindowStats => ({
  requests: 0,
  tokens: 0,
  cost: 0,
  standard_cost: 0,
  user_cost: 0
})

const setUsageBatchLoading = (accountID: number, loadingState: boolean) => {
  usageBatchLoadingByAccountId.value = {
    ...usageBatchLoadingByAccountId.value,
    [String(accountID)]: loadingState
  }
}

const setUsageBatchState = (accountID: number, usage: AccountUsageInfo | null, error: string | null) => {
  const key = String(accountID)
  usageBatchByAccountId.value = {
    ...usageBatchByAccountId.value,
    [key]: usage
  }
  usageBatchErrorByAccountId.value = {
    ...usageBatchErrorByAccountId.value,
    [key]: error
  }
}

const applyUsageBatchState = (
  accountIDs: number[],
  usageMap: Record<string, AccountUsageInfo | null | undefined>,
  errorMap: Record<string, string | null | undefined>,
  requestTokensByAccount?: Record<string, number>
) => {
  const now = Date.now()
  const nextUsage = { ...usageBatchByAccountId.value }
  const nextErrors = { ...usageBatchErrorByAccountId.value }
  const nextLoading = { ...usageBatchLoadingByAccountId.value }
  const accountsByID = new Map([...accounts.value, ...fleetAccounts.value].map(account => [account.id, account]))

  for (const accountID of accountIDs) {
    const key = String(accountID)
    if (
      requestTokensByAccount &&
      (usageBatchRequestTokenByAccountId.value[key] ?? 0) !== requestTokensByAccount[key]
    ) {
      continue
    }

    const incoming = usageMap[key]
    const account = accountsByID.get(accountID)
    const usage = incoming && account?.platform === 'anthropic'
      ? mergeClaudeUsageObservations(nextUsage[key], incoming)
      : incoming
    const error = errorMap[key] || incoming?.error || null
    if (usage) {
      nextUsage[key] = usage
      usageBatchCache.set(accountID, { data: usage, ts: now })
    } else if (!error) {
      nextUsage[key] = null
      usageBatchCache.delete(accountID)
    }
    nextErrors[key] = error
    if (!error && incoming && !incoming.cached && (incoming.source === 'active' || incoming.source === 'mixed')) {
      delete capacityUsageQueryErrors.value[key]
    }
    nextLoading[key] = false
  }

  usageBatchByAccountId.value = nextUsage
  usageBatchErrorByAccountId.value = nextErrors
  usageBatchLoadingByAccountId.value = nextLoading
}

const handleAccountUsageLoaded = (accountID: number, usage: AccountUsageInfo) => {
  const key = String(accountID)
  if (usageBatchByAccountId.value[key] === usage) return
  const account = fleetAccounts.value.find(row => row.id === accountID) ?? accounts.value.find(row => row.id === accountID)
  if (account?.platform === 'anthropic') usage = mergeClaudeUsageObservations(usageBatchByAccountId.value[key], usage)
  usageBatchRequestTokenByAccountId.value[key] = ++usageBatchRequestToken
  pendingUsageBatchIds.delete(accountID)
  usageBatchLoadingByAccountId.value[key] = false
  usageBatchCache.set(accountID, { data: usage, ts: Date.now() })
  setUsageBatchState(accountID, usage, usage.error || usageBatchErrorByAccountId.value[key] || null)
}

const capacityUsageQueryErrors = ref<Record<string, string>>({})
const handleUsageQueryError = (accountID: number, error: string | null) => {
  const key = String(accountID)
  if (error) capacityUsageQueryErrors.value[key] = error
  else delete capacityUsageQueryErrors.value[key]
  usageBatchErrorByAccountId.value[key] = error
}
// Fleet table: every filtered account with its capacity, today's traffic, and status.
const fleetTodayStats = ref<Record<string, WindowStats>>({})
const fleetTodayLoading = ref(false)
let fleetTodaySeq = 0
const refreshFleetTodayStats = async (accountIDs: number[]) => {
  const seq = ++fleetTodaySeq
  if (!accountIDs.length) {
    fleetTodayStats.value = {}
    fleetTodayLoading.value = false
    return
  }
  fleetTodayLoading.value = true
  try {
    const result = await adminAPI.accounts.getBatchTodayStats(accountIDs)
    if (seq !== fleetTodaySeq) return
    const stats = result?.stats ?? {}
    fleetTodayStats.value = Object.fromEntries(
      accountIDs.map((id) => [String(id), stats[String(id)] ?? buildDefaultTodayStats()])
    )
  } catch (error) {
    if (seq !== fleetTodaySeq) return
    console.error('Failed to load fleet today stats:', error)
  } finally {
    if (seq === fleetTodaySeq) fleetTodayLoading.value = false
  }
}

const fleetNow = ref(new Date())
useIntervalFn(() => { fleetNow.value = new Date() }, 60_000)
watch(
  () => [fleetAccounts.value, usageBatchByAccountId.value],
  () => { fleetNow.value = new Date() },
  { flush: 'sync' }
)
const fleetErrorsByAccountId = computed<Record<string, string | null | undefined>>(() => ({
  ...usageBatchErrorByAccountId.value,
  ...capacityUsageQueryErrors.value,
}))
const todayFor = (id: number) => fleetTodayStats.value[String(id)] ?? todayStatsByAccountId.value[String(id)] ?? null
const allFleetRows = computed(() => fleetAccounts.value.map((account) => {
  const key = String(account.id)
  return buildFleetRow(account, usageBatchByAccountId.value[key], fleetErrorsByAccountId.value[key], todayFor(account.id), fleetNow.value)
}))
const fleetStatusCounts = computed(() => allFleetRows.value.reduce<Record<OperatorAccountStatus, number>>((counts, row) => {
  counts[row.status] += 1
  return counts
}, { active: 0, limited: 0, error: 0, disabled: 0 }))
const visibleFleetRows = computed(() => sortFleetRows(
  operatorStatus.value === 'all'
    ? allFleetRows.value
    : allFleetRows.value.filter((row) => row.status === operatorStatus.value),
  fleetSort
))
const statusSegments = computed(() => [
  { value: 'all', label: t('common.all'), count: allFleetRows.value.length, dot: '' },
  ...OPERATOR_STATUSES.map((status) => ({
    value: status,
    label: t(`admin.viz.states.${status}`),
    count: fleetStatusCounts.value[status],
    dot: STATUS_DOT[status],
  })),
])

// Provider chips stay stable while one provider is filtered: remember what the unfiltered fleet holds.
const knownPlatformCounts = ref<Record<string, number>>({})
const providerChips = computed(() => {
  const counts = { ...knownPlatformCounts.value }
  if (params.platform && counts[params.platform] === undefined) counts[params.platform] = fleetAccounts.value.length
  return Object.keys(counts)
    .sort((left, right) => PLATFORM_ORDER.indexOf(left) - PLATFORM_ORDER.indexOf(right))
    .map((value) => ({ value, label: providerLabel(value), count: counts[value] }))
})
const hasActiveFleetFilters = computed(() => Boolean(
  operatorStatus.value !== 'all' ||
  params.search || params.platform || params.type || params.status ||
  params.group || params.privacy_mode || params.auto_warmup
))
const resetFleetFilters = () => {
  operatorStatus.value = 'all'
  Object.assign(params, { search: '', platform: '', type: '', status: '', group: '', privacy_mode: '', auto_warmup: '' })
  debouncedReload()
}
const toggleVisibleFleet = (checked: boolean) => {
  batchUpdate((draft) => {
    for (const row of visibleFleetRows.value) {
      if (checked) draft.add(row.account.id)
      else draft.delete(row.account.id)
    }
  })
}

const flushQueuedUsageBatch = async () => {
  usageBatchFlushTimer = null
  const accountIDs = Array.from(pendingUsageBatchIds)
  const force = queuedUsageBatchForce
  pendingUsageBatchIds.clear()
  queuedUsageBatchForce = false

  if (accountIDs.length === 0) return

  const requestTokensByAccount = accountIDs.reduce<Record<string, number>>((acc, accountID) => {
    acc[String(accountID)] = usageBatchRequestTokenByAccountId.value[String(accountID)] ?? 0
    return acc
  }, {})

  try {
    const result = await adminAPI.accounts.getBatchUsage(accountIDs, force)
    applyUsageBatchState(accountIDs, result.usage ?? {}, result.errors ?? {}, requestTokensByAccount)
  } catch (error) {
    applyUsageBatchState(
      accountIDs,
      {},
      Object.fromEntries(accountIDs.map((id) => [String(id), 'Failed'])),
      requestTokensByAccount
    )
    console.error('Failed to load account usage batch:', error)
  }
}

const queueBatchedUsage = (account: Account, options?: { force?: boolean }) => {
  if (!supportsBatchAccountUsage(account)) return

  const force = options?.force === true
  const cacheKey = account.id
  const key = String(cacheKey)
  if (!force && usageBatchLoadingByAccountId.value[key]) return

  if (force) {
    usageBatchCache.delete(cacheKey)
  } else {
    const cached = usageBatchCache.get(cacheKey)
    if (cached && Date.now() - cached.ts < USAGE_BATCH_CACHE_TTL) {
      setUsageBatchState(cacheKey, cached.data, usageBatchErrorByAccountId.value[key] ?? cached.data.error ?? null)
      setUsageBatchLoading(cacheKey, false)
      return
    }
  }

  usageBatchErrorByAccountId.value = {
    ...usageBatchErrorByAccountId.value,
    [key]: null
  }
  usageBatchRequestTokenByAccountId.value = {
    ...usageBatchRequestTokenByAccountId.value,
    [key]: ++usageBatchRequestToken
  }
  setUsageBatchLoading(cacheKey, true)
  pendingUsageBatchIds.add(cacheKey)
  queuedUsageBatchForce = queuedUsageBatchForce || force

  if (usageBatchFlushTimer !== null) return
  usageBatchFlushTimer = setTimeout(() => {
    void flushQueuedUsageBatch()
  }, 0)
}

const refreshTodayStatsBatch = async () => {
  // Why this checks both columns:
  // - today_stats column shows dedicated today's metrics.
  // - usage column also embeds today's stats for Key/Bedrock rows.
  // So we only skip fetching when BOTH columns are hidden.
  if (hiddenColumns.has('today_stats') && hiddenColumns.has('usage')) {
    todayStatsLoading.value = false
    todayStatsError.value = null
    return
  }

  const accountIDs = accounts.value.map(account => account.id)
  const reqSeq = ++todayStatsReqSeq.value
  if (accountIDs.length === 0) {
    todayStatsByAccountId.value = {}
    todayStatsError.value = null
    todayStatsLoading.value = false
    return
  }

  todayStatsLoading.value = true
  todayStatsError.value = null

  try {
    const result = await adminAPI.accounts.getBatchTodayStats(accountIDs)
    if (reqSeq !== todayStatsReqSeq.value) return
    const serverStats = result.stats ?? {}
    const nextStats: Record<string, WindowStats> = {}
    for (const accountID of accountIDs) {
      const key = String(accountID)
      nextStats[key] = serverStats[key] ?? buildDefaultTodayStats()
    }
    todayStatsByAccountId.value = nextStats
  } catch (error) {
    if (reqSeq !== todayStatsReqSeq.value) return
    todayStatsError.value = 'Failed'
    console.error('Failed to load account today stats:', error)
  } finally {
    if (reqSeq === todayStatsReqSeq.value) {
      todayStatsLoading.value = false
    }
  }
}

const autoRefreshIntervalLabel = (sec: number) => {
  if (sec === 5) return t('admin.accounts.refreshInterval5s')
  if (sec === 10) return t('admin.accounts.refreshInterval10s')
  if (sec === 15) return t('admin.accounts.refreshInterval15s')
  if (sec === 30) return t('admin.accounts.refreshInterval30s')
  return `${sec}s`
}

const formatSchedulerScore = (value: unknown): string => {
  const num = Number(value)
  if (!Number.isFinite(num)) return '-'
  return num.toFixed(6).replace(/\.?0+$/, '')
}

const formatStickySchedulerScore = (score: AccountSchedulerGroupScore): string => {
  if (!score) return '-'
  if (score.sticky_score_infinity) return '+∞'
  return formatSchedulerScore(score.sticky_score)
}

const getSchedulerScoreRows = (account: Account): AccountSchedulerGroupScore[] => {
  const groupRows = Array.isArray(account.scheduler_scores)
    ? account.scheduler_scores.filter(score => score.group_id != null)
    : []
  if (groupRows.length) return groupRows
  // 未分组账号没有分组维度分数，回退展示后端返回的基础分
  if (account.scheduler_score) {
    return [{ group_id: null, ...account.scheduler_score }]
  }
  return []
}

const formatSchedulerScoreGroup = (score: AccountSchedulerGroupScore): string => {
  if ('group_name' in score && score.group_name) return score.group_name
  if ('group_id' in score && score.group_id != null) return `#${score.group_id}`
  return t('admin.accounts.schedulerScore.ungrouped')
}

const loadSavedColumns = () => {
  try {
    const saved = localStorage.getItem(HIDDEN_COLUMNS_KEY)
    if (saved) {
      const parsed = JSON.parse(saved) as string[]
      parsed.forEach(key => {
        hiddenColumns.add(key)
      })
      // Older saved column layouts may have scheduler_score visible; migrate them to the new safe default once.
      if (localStorage.getItem(HIDDEN_COLUMNS_VERSION_KEY) !== HIDDEN_COLUMNS_CURRENT_VERSION) {
        hiddenColumns.add('scheduler_score')
        localStorage.setItem(HIDDEN_COLUMNS_KEY, JSON.stringify([...hiddenColumns]))
        localStorage.setItem(HIDDEN_COLUMNS_VERSION_KEY, HIDDEN_COLUMNS_CURRENT_VERSION)
      }
    } else {
      DEFAULT_HIDDEN_COLUMNS.forEach(key => {
        hiddenColumns.add(key)
      })
      localStorage.setItem(HIDDEN_COLUMNS_VERSION_KEY, HIDDEN_COLUMNS_CURRENT_VERSION)
    }
  } catch (e) {
    console.error('Failed to load saved columns:', e)
    DEFAULT_HIDDEN_COLUMNS.forEach(key => {
      hiddenColumns.add(key)
    })
  }
}

const saveColumnsToStorage = () => {
  try {
    localStorage.setItem(HIDDEN_COLUMNS_KEY, JSON.stringify([...hiddenColumns]))
    localStorage.setItem(HIDDEN_COLUMNS_VERSION_KEY, HIDDEN_COLUMNS_CURRENT_VERSION)
  } catch (e) {
    console.error('Failed to save columns:', e)
  }
}

const loadSavedAutoRefresh = () => {
  try {
    const saved = localStorage.getItem(AUTO_REFRESH_STORAGE_KEY)
    if (!saved) return
    const parsed = JSON.parse(saved) as { enabled?: boolean; interval_seconds?: number }
    autoRefreshEnabled.value = parsed.enabled === true
    const interval = Number(parsed.interval_seconds)
    if (autoRefreshIntervals.includes(interval as any)) {
      autoRefreshIntervalSeconds.value = interval as any
    }
  } catch (e) {
    console.error('Failed to load saved auto refresh settings:', e)
  }
}

const saveAutoRefreshToStorage = () => {
  try {
    localStorage.setItem(
      AUTO_REFRESH_STORAGE_KEY,
      JSON.stringify({
        enabled: autoRefreshEnabled.value,
        interval_seconds: autoRefreshIntervalSeconds.value
      })
    )
  } catch (e) {
    console.error('Failed to save auto refresh settings:', e)
  }
}

if (typeof window !== 'undefined') {
  loadSavedColumns()
  loadSavedAutoRefresh()
}

const setAutoRefreshEnabled = (enabled: boolean) => {
  autoRefreshEnabled.value = enabled
  saveAutoRefreshToStorage()
  if (enabled) {
    autoRefreshLastAttemptAt.value = Date.now()
    autoRefreshCountdown.value = autoRefreshIntervalSeconds.value
    resumeAutoRefresh()
  } else {
    pauseAutoRefresh()
    autoRefreshCountdown.value = 0
  }
}

const setAutoRefreshInterval = (seconds: (typeof autoRefreshIntervals)[number]) => {
  autoRefreshIntervalSeconds.value = seconds
  saveAutoRefreshToStorage()
  if (autoRefreshEnabled.value) {
    autoRefreshLastAttemptAt.value = Date.now()
    autoRefreshCountdown.value = seconds
  }
}

const toggleColumn = (key: string) => {
  const wasHidden = hiddenColumns.has(key)
  if (hiddenColumns.has(key)) {
    hiddenColumns.delete(key)
  } else {
    hiddenColumns.add(key)
  }
  saveColumnsToStorage()
  if ((key === 'today_stats' || key === 'usage') && wasHidden) {
    refreshTodayStatsBatch().catch((error) => {
      console.error('Failed to load account today stats after showing column:', error)
    })
  }
  if (key === 'scheduler_score') {
    // The server only returns scheduler scores when this column is visible, so reload the current page immediately.
    syncAccountListDerivedParams()
    load().catch((error) => {
      console.error('Failed to reload accounts after toggling scheduler score column:', error)
    })
  }
}

const isColumnVisible = (key: string) => !hiddenColumns.has(key)
const shouldIncludeSchedulerScore = () => isColumnVisible('scheduler_score')
const syncAccountListDerivedParams = () => {
  // Keep every load path, including auto-refresh and sorting, aligned with the current column visibility.
  const requestParams = params as any
  requestParams.include_scheduler_score = shouldIncludeSchedulerScore() ? '1' : '0'
}

const {
  items: accounts,
  loading,
  params,
  pagination,
  load: baseLoad,
  reload: baseReload,
  debouncedReload: baseDebouncedReload,
  handlePageChange: baseHandlePageChange,
  handlePageSizeChange: baseHandlePageSizeChange
} = useTableLoader<AccountListItem, any>({
  fetchFn: adminAPI.accounts.list,
  initialParams: {
    platform: '',
    type: '',
    status: '',
    privacy_mode: '',
    auto_warmup: ['enabled', 'disabled'].includes(String(routeAutoWarmup)) ? String(routeAutoWarmup) : '',
    group: '',
    search: typeof routeSearch === 'string' ? routeSearch : '',
    lite: '1',
    include_scheduler_score: shouldIncludeSchedulerScore() ? '1' : '0',
    sort_by: sortState.sort_by,
    sort_order: sortState.sort_order
  }
})

const {
  selectedSet,
  selectedIds: selIds,
  allVisibleSelected,
  isSelected,
  setSelectedIds,
  select,
  deselect,
  toggle: toggleSel,
  clear: clearSelectedIds,
  removeMany: removeSelectedAccounts,
  toggleVisible,
  selectVisible: selectCurrentPage,
  batchUpdate
} = useTableSelection<AccountListItem>({
  rows: accounts,
  getId: (account) => account.id
})

const selectingAllResults = ref(false)
const selectedAllResultIDs = ref<Set<number> | null>(null)
const selectionRequestVersion = ref(0)
const allResultsSelected = computed(() => {
  const snapshot = selectedAllResultIDs.value
  if (!snapshot || snapshot.size === 0 || snapshot.size !== selectedSet.value.size) return false
  return Array.from(snapshot).every(id => selectedSet.value.has(id))
})

const clearSelection = () => {
  selectionRequestVersion.value++
  selectingAllResults.value = false
  selectedAllResultIDs.value = null
  clearSelectedIds()
}

const selectPage = () => {
  selectCurrentPage()
}

const swipeVirtualContext: SwipeSelectVirtualContext = {
  getVirtualizer: () => dataTableRef.value?.virtualizer ?? null,
  getSortedData: () => dataTableRef.value?.sortedData ?? accounts.value,
  getRowId: (row: any) => row.id,
}

useSwipeSelect(accountTableRef, {
  isSelected,
  select,
  deselect,
  batchUpdate
}, swipeVirtualContext)

const resetAutoRefreshCache = () => {
  autoRefreshController?.abort()
  autoRefreshETag.value = null
  upstreamBillingRateETag.value = null
}

const buildFleetFilters = () => ({
  platform: params.platform || '',
  type: params.type || '',
  status: params.status || '',
  group: params.group || '',
  privacy_mode: params.privacy_mode || '',
  auto_warmup: params.auto_warmup || '',
  search: params.search || ''
})

const loadFleetCapacity = async (forceUsage = false) => {
  const currentSeq = ++fleetLoadSeq
  fleetLoading.value = true
  fleetError.value = false
  let usageAccountIDs: number[] = []
  let usageRequestTokens: Record<string, number> = {}

  try {
    const pageSize = 1000
    const filters = buildFleetFilters()
    const firstPage = await adminAPI.accounts.list(1, pageSize, filters)
    const rows = [...firstPage.items]
    for (let page = 2; page <= firstPage.pages; page += 1) {
      if (currentSeq !== fleetLoadSeq) return
      const result = await adminAPI.accounts.list(page, pageSize, filters)
      rows.push(...result.items)
    }
    if (currentSeq !== fleetLoadSeq) return

    usageAccountIDs = rows.filter(supportsBatchAccountUsage).map((account) => account.id)
    let usage: Record<string, AccountUsageInfo | null> = {}
    let errors: Record<string, string | null> = {}
    let usageLoaded = true
    if (usageAccountIDs.length) {
      const nextTokens = { ...usageBatchRequestTokenByAccountId.value }
      const nextLoading = { ...usageBatchLoadingByAccountId.value }
      for (const accountID of usageAccountIDs) {
        const key = String(accountID)
        const token = ++usageBatchRequestToken
        nextTokens[key] = token
        nextLoading[key] = true
        usageRequestTokens[key] = token
      }
      usageBatchRequestTokenByAccountId.value = nextTokens
      usageBatchLoadingByAccountId.value = nextLoading

      try {
        const result = await adminAPI.accounts.getBatchUsage(usageAccountIDs, forceUsage)
        usage = result.usage ?? {}
        errors = result.errors ?? {}
      } catch (error) {
        usageLoaded = false
        errors = Object.fromEntries(usageAccountIDs.map((id) => [String(id), 'Failed']))
        console.error('Failed to load fleet account usage:', error)
      }
    }
    if (currentSeq !== fleetLoadSeq) return

    fleetAccounts.value = rows
    if (!filters.platform) {
      knownPlatformCounts.value = rows.reduce<Record<string, number>>((counts, account) => {
        counts[account.platform] = (counts[account.platform] ?? 0) + 1
        return counts
      }, {})
    }
    void refreshFleetTodayStats(rows.map((account) => account.id))
    applyUsageBatchState(usageAccountIDs, usage, errors, usageRequestTokens)
    usageLoaded = usageLoaded && usageAccountIDs.every(id => !usageBatchErrorByAccountId.value[String(id)])
    return usageLoaded
  } catch (error) {
    if (currentSeq !== fleetLoadSeq) return
    if (usageAccountIDs.length) {
      applyUsageBatchState(
        usageAccountIDs,
        {},
        Object.fromEntries(usageAccountIDs.map((id) => [String(id), 'Failed'])),
        usageRequestTokens
      )
    }
    fleetError.value = true
    console.error('Failed to load filtered account fleet:', error)
    return false
  } finally {
    if (currentSeq === fleetLoadSeq) {
      fleetLoading.value = false
      fleetLoadedOnce.value = true
    }
  }
}

type AccountLoadOptions = {
  refreshTodayStats?: boolean
  forceFleetUsage?: boolean
}

const load = async (options: AccountLoadOptions = {}) => {
  const requestParams = params as any
  syncAccountListDerivedParams()
  hasPendingListSync.value = false
  resetAutoRefreshCache()
  pendingTodayStatsRefresh.value = false
  requestParams.lite = '1'
  const [tableResult, fleetResult] = await Promise.allSettled([
    baseLoad(),
    loadFleetCapacity(options.forceFleetUsage ?? false)
  ])
  if (tableResult.status === 'rejected') throw tableResult.reason
  if (options.refreshTodayStats !== false) await refreshTodayStatsBatch()
  return (
    fleetResult.status === 'fulfilled' &&
    fleetResult.value !== false &&
    todayStatsError.value === null
  )
}

const reload = async () => {
  syncAccountListDerivedParams()
  hasPendingListSync.value = false
  resetAutoRefreshCache()
  pendingTodayStatsRefresh.value = false
  await Promise.all([baseReload(), loadFleetCapacity()])
  await refreshTodayStatsBatch()
}

const buildUpstreamBillingRateFilters = () => {
  const rawParams = toRaw(params) as Record<string, unknown>
  return {
    platform: typeof rawParams.platform === 'string' ? rawParams.platform : '',
    type: typeof rawParams.type === 'string' ? rawParams.type : '',
    status: typeof rawParams.status === 'string' ? rawParams.status : '',
    group: typeof rawParams.group === 'string' ? rawParams.group : '',
    search: typeof rawParams.search === 'string' ? rawParams.search : '',
    privacy_mode: typeof rawParams.privacy_mode === 'string' ? rawParams.privacy_mode : '',
    auto_warmup: typeof rawParams.auto_warmup === 'string' ? rawParams.auto_warmup : '',
    sort_by: sortState.sort_by,
    sort_order: sortState.sort_order
  }
}

const sameAccountIDOrder = (left: number[], right: number[]) =>
  left.length === right.length && left.every((id, index) => id === right[index])

const upstreamBillingRateContextKey = () => JSON.stringify({
  page: pagination.page,
  pageSize: pagination.page_size,
  filters: buildUpstreamBillingRateFilters()
})

const applyUpstreamBillingRateSnapshots = async (
  result: NonNullable<Awaited<ReturnType<typeof adminAPI.accounts.getUpstreamBillingRatesWithEtag>>['data']>
) => {
  const nextIDs = result.items.map(item => item.account_id)
  const currentIDs = accounts.value.map(account => account.id)

  // The compact response cannot fill a row that crossed a page boundary.
  // Only that case needs the expensive, full account-list request.
  if (result.total !== pagination.total || !sameAccountIDOrder(nextIDs, currentIDs)) {
    try {
      await load({ refreshTodayStats: false })
    } catch (error) {
      console.error('Failed to reconcile upstream billing sort:', error)
    }
    return
  }

  const itemsByID = new Map(result.items.map(item => [item.account_id, item]))
  let changed = false
  const nextAccounts = accounts.value.map(account => {
    const item = itemsByID.get(account.id)
    if (!item) return account
    const nextSnapshot = item.snapshot ?? null
    const previousSnapshot = account.extra?.upstream_billing_probe ?? null
    if (JSON.stringify(previousSnapshot) === JSON.stringify(nextSnapshot)) return account

    const nextExtra = { ...(account.extra ?? {}) }
    if (nextSnapshot) nextExtra.upstream_billing_probe = nextSnapshot
    else delete nextExtra.upstream_billing_probe
    const nextAccount = {
      ...account,
      ...(typeof nextSnapshot?.synced_rate_multiplier === 'number'
        ? { rate_multiplier: nextSnapshot.synced_rate_multiplier }
        : {}),
      extra: nextExtra
    }
    syncAccountRefs(nextAccount)
    changed = true
    return nextAccount
  })

  if (changed) {
    accounts.value = nextAccounts
    upstreamBillingNow.value = Date.now()
  }
}

const refreshUpstreamBillingRates = async (force = false) => {
  if (upstreamBillingRateRefreshing.value || loading.value || accounts.value.length === 0) return
  if (!force && (
    probingUpstreamBilling.size > 0 ||
    isAnyModalOpen.value ||
    menu.show ||
    showAccountToolsDropdown.value ||
    showAutoRefreshDropdown.value ||
    (typeof document !== 'undefined' && document.hidden)
  )) return

  const controller = new AbortController()
  upstreamBillingRateAbortController = controller
  upstreamBillingRateRefreshing.value = true
  try {
    syncAccountListDerivedParams()
    const requestContextKey = upstreamBillingRateContextKey()
    const result = await adminAPI.accounts.getUpstreamBillingRatesWithEtag(
      pagination.page,
      pagination.page_size,
      buildUpstreamBillingRateFilters(),
      { etag: force ? null : upstreamBillingRateETag.value, signal: controller.signal }
    )
    if (loading.value || requestContextKey !== upstreamBillingRateContextKey()) return
    if (result.etag) upstreamBillingRateETag.value = result.etag
    if (!result.notModified && result.data) await applyUpstreamBillingRateSnapshots(result.data)
  } catch (error) {
    const refreshError = error as { name?: string; code?: string }
    if (refreshError.name !== 'AbortError' && refreshError.name !== 'CanceledError' && refreshError.code !== 'ERR_CANCELED') {
      console.error('Failed to refresh upstream billing rates:', error)
    }
  } finally {
    if (upstreamBillingRateAbortController === controller) upstreamBillingRateAbortController = null
    upstreamBillingRateRefreshing.value = false
  }
}

const refreshUpstreamBillingSortedList = async (force = false) => {
  if (!force && sortState.sort_by !== 'upstream_billing_rate') return
  await refreshUpstreamBillingRates(force)
}

useIntervalFn(() => { void refreshUpstreamBillingRates() }, 5 * 60_000, { immediate: false })

const debouncedReload = () => {
  clearSelection()
  syncAccountListDerivedParams()
  hasPendingListSync.value = false
  resetAutoRefreshCache()
  pendingTodayStatsRefresh.value = true
  pendingFleetRefresh.value = true
  baseDebouncedReload()
}

const handlePageChange = (page: number) => {
  syncAccountListDerivedParams()
  hasPendingListSync.value = false
  resetAutoRefreshCache()
  pendingTodayStatsRefresh.value = true
  baseHandlePageChange(page)
}

const handlePageSizeChange = (size: number) => {
  syncAccountListDerivedParams()
  hasPendingListSync.value = false
  resetAutoRefreshCache()
  pendingTodayStatsRefresh.value = true
  baseHandlePageSizeChange(size)
}

const handleSort = (key: string, order: AccountSortOrder) => {
  sortState.sort_by = key
  sortState.sort_order = order
  const requestParams = params as any
  requestParams.sort_by = key
  requestParams.sort_order = order
  syncAccountListDerivedParams()
  pagination.page = 1
  hasPendingListSync.value = false
  resetAutoRefreshCache()
  pendingTodayStatsRefresh.value = true
  load()
}

watch(loading, (isLoading, wasLoading) => {
  if (wasLoading && !isLoading) {
    upstreamBillingNow.value = Date.now()
  }
  if (wasLoading && !isLoading && pendingTodayStatsRefresh.value) {
    pendingTodayStatsRefresh.value = false
    refreshTodayStatsBatch().catch((error) => {
      console.error('Failed to refresh account today stats after table load:', error)
    })
  }
  if (wasLoading && !isLoading && pendingFleetRefresh.value) {
    pendingFleetRefresh.value = false
    void loadFleetCapacity()
  }
})

const isAnyModalOpen = computed(() => {
  return (
    showCreate.value ||
    showEdit.value ||
    showSync.value ||
    showImportData.value ||
    showExportDataDialog.value ||
    showBulkEdit.value ||
    showTempUnsched.value ||
    showDeleteDialog.value ||
    showReAuth.value ||
    showTest.value ||
    showStats.value ||
    showSchedulePanel.value ||
    showErrorPassthrough.value ||
    showTLSFingerprintProfiles.value
  )
})

const enterAutoRefreshSilentWindow = () => {
  autoRefreshSilentUntil.value = Date.now() + AUTO_REFRESH_SILENT_WINDOW_MS
  autoRefreshCountdown.value = autoRefreshIntervalSeconds.value
}

const inAutoRefreshSilentWindow = () => {
  return Date.now() < autoRefreshSilentUntil.value
}

const shouldReplaceAutoRefreshRow = (current: Account, next: Account) => {
  return (
    current.updated_at !== next.updated_at ||
    current.current_concurrency !== next.current_concurrency ||
    current.current_rpm !== next.current_rpm ||
    current.last_used_at !== next.last_used_at ||
    current.current_window_cost !== next.current_window_cost ||
    current.active_sessions !== next.active_sessions ||
    current.schedulable !== next.schedulable ||
    current.status !== next.status ||
    current.rate_limit_reset_at !== next.rate_limit_reset_at ||
    current.overload_until !== next.overload_until ||
    current.temp_unschedulable_until !== next.temp_unschedulable_until ||
    buildOpenAIUsageRefreshKey(current) !== buildOpenAIUsageRefreshKey(next) ||
    buildGrokUsageRefreshKey(current) !== buildGrokUsageRefreshKey(next)
  )
}

const syncAccountRefs = (nextAccount: Account) => {
  if (edAcc.value?.id === nextAccount.id) edAcc.value = nextAccount
  if (reAuthAcc.value?.id === nextAccount.id) reAuthAcc.value = nextAccount
  if (tempUnschedAcc.value?.id === nextAccount.id) tempUnschedAcc.value = nextAccount
  if (deletingAcc.value?.id === nextAccount.id) deletingAcc.value = nextAccount
  if (menu.acc?.id === nextAccount.id) menu.acc = nextAccount
}

const mergeAccountsIncrementally = (nextRows: Account[]) => {
  const currentRows = accounts.value
  const currentByID = new Map(currentRows.map(row => [row.id, row]))
  let changed = nextRows.length !== currentRows.length
  const mergedRows = nextRows.map((nextRow) => {
    const currentRow = currentByID.get(nextRow.id)
    if (!currentRow) {
      changed = true
      return nextRow
    }
    if (shouldReplaceAutoRefreshRow(currentRow, nextRow)) {
      changed = true
      syncAccountRefs(nextRow)
      return nextRow
    }
    return currentRow
  })
  if (!changed) {
    for (let i = 0; i < mergedRows.length; i += 1) {
      if (mergedRows[i].id !== currentRows[i]?.id) {
        changed = true
        break
      }
    }
  }
  if (changed) {
    accounts.value = mergedRows
  }
}

const refreshAccountsIncrementally = async () => {
  if (autoRefreshFetching.value) return
  syncAccountListDerivedParams()
  const controller = new AbortController()
  autoRefreshController = controller
  autoRefreshFetching.value = true
  try {
    const result = await adminAPI.accounts.listWithEtag(
      pagination.page,
      pagination.page_size,
      { ...toRaw(params) },
      { etag: autoRefreshETag.value, signal: controller.signal }
    )

    // Filters, sorting or paging may have changed while the request was pending.
    if (controller.signal.aborted) return
    if (!result.notModified || result.etag) autoRefreshETag.value = result.etag
    if (!result.notModified && result.data) {
      pagination.total = result.data.total || 0
      pagination.pages = result.data.pages || 0
      mergeAccountsIncrementally(result.data.items || [])
      hasPendingListSync.value = false
    }
    upstreamBillingNow.value = Date.now()

    await Promise.all([loadFleetCapacity(), refreshTodayStatsBatch()])
  } catch (error) {
    if (!controller.signal.aborted) console.error('Auto refresh failed:', error)
  } finally {
    autoRefreshController = null
    autoRefreshFetching.value = false
  }
}

const handleManualRefresh = async () => {
  if (refreshing.value || autoRefreshFetching.value || loading.value || fleetLoading.value) return
  refreshing.value = true
  try {
    const results = await Promise.allSettled([
      load({ forceFleetUsage: true }),
      loadUpstreamBillingProbeGlobalState()
    ])
    const rejected = results.find((result): result is PromiseRejectedResult => result.status === 'rejected')
    const incomplete = results.some((result) => result.status === 'fulfilled' && result.value === false)
    if (rejected || incomplete) {
      appStore.showError(
        rejected
          ? extractApiErrorMessage(rejected.reason, t('common.error'))
          : t('common.error')
      )
      return
    }

    autoRefreshLastAttemptAt.value = Date.now()
    if (autoRefreshEnabled.value) autoRefreshCountdown.value = autoRefreshIntervalSeconds.value
  } finally {
    refreshing.value = false
  }
}

const loadUpstreamBillingProbeGlobalState = async () => {
  try {
    const settings = await adminAPI.accounts.getUpstreamBillingProbeSettings()
    upstreamBillingProbeGloballyEnabled.value = settings.enabled
    return true
  } catch (error) {
    console.error('Failed to load upstream billing probe settings:', error)
    return false
  }
}

const closeAccountToolsDropdown = () => {
  showAccountToolsDropdown.value = false
}

const updateAccountToolsDropdownPosition = () => {
  const trigger = accountToolsTriggerRef.value
  if (!trigger) return

  const position = getFloatingPanelPosition(
    trigger.getBoundingClientRect(),
    document.documentElement.clientWidth || window.innerWidth,
    window.innerHeight
  )
  Object.assign(accountToolsDropdownPosition, position)
}

const toggleAccountToolsDropdown = () => {
  const nextVisible = !showAccountToolsDropdown.value
  showAutoRefreshDropdown.value = false
  if (nextVisible) updateAccountToolsDropdownPosition()
  showAccountToolsDropdown.value = nextVisible
}

const openSyncFromCrs = () => {
  closeAccountToolsDropdown()
  showSync.value = true
}

const openImportData = () => {
  closeAccountToolsDropdown()
  showImportData.value = true
}

const openExportDataDialogFromMenu = () => {
  closeAccountToolsDropdown()
  openExportDataDialog()
}

const openErrorPassthrough = () => {
  closeAccountToolsDropdown()
  showErrorPassthrough.value = true
}

const openTLSFingerprintProfiles = () => {
  closeAccountToolsDropdown()
  showTLSFingerprintProfiles.value = true
}

const syncPendingListChanges = async () => {
  hasPendingListSync.value = false
  await load()
}

const autoRefreshPaused = () => (
  document.hidden ||
  loading.value ||
  fleetLoading.value ||
  refreshing.value ||
  autoRefreshFetching.value ||
  isAnyModalOpen.value ||
  menu.show ||
  showAccountToolsDropdown.value ||
  showAutoRefreshDropdown.value
)

const runAutoRefreshAttempt = async () => {
  if (!autoRefreshEnabled.value || autoRefreshPaused()) return false
  autoRefreshLastAttemptAt.value = Date.now()
  await refreshAccountsIncrementally()
  autoRefreshCountdown.value = autoRefreshIntervalSeconds.value
  return true
}

const handleVisibilityChange = () => {
  if (document.hidden || !autoRefreshEnabled.value) return
  if (inAutoRefreshSilentWindow()) {
    autoRefreshCountdown.value = Math.max(
      0,
      Math.ceil((autoRefreshSilentUntil.value - Date.now()) / 1000)
    )
    return
  }

  const intervalMs = autoRefreshIntervalSeconds.value * 1000
  const elapsedMs = Date.now() - autoRefreshLastAttemptAt.value
  if (elapsedMs < intervalMs) {
    autoRefreshCountdown.value = Math.max(1, Math.ceil((intervalMs - elapsedMs) / 1000))
    return
  }

  autoRefreshCountdown.value = 0
  void runAutoRefreshAttempt()
}

const { pause: pauseAutoRefresh, resume: resumeAutoRefresh } = useIntervalFn(
  async () => {
    if (!autoRefreshEnabled.value) return
    if (autoRefreshPaused()) return
    if (inAutoRefreshSilentWindow()) {
      autoRefreshCountdown.value = Math.max(
        0,
        Math.ceil((autoRefreshSilentUntil.value - Date.now()) / 1000)
      )
      return
    }

    if (autoRefreshCountdown.value > 1) {
      autoRefreshCountdown.value -= 1
      return
    }

    autoRefreshCountdown.value = 0
    await runAutoRefreshAttempt()
  },
  1000,
  { immediate: false }
)

const GROK_QUOTA_SIGNAL_MAX_AGE_MS = 24 * 60 * 60 * 1000
const GROK_QUOTA_SIGNAL_MAX_FUTURE_SKEW_MS = 5 * 60 * 1000

function firstNonBlankString(...values: unknown[]): string | undefined {
  return values.find((value): value is string => (
    typeof value === 'string' && value.trim().length > 0
  ))
}

function normalizeGrokPlanKey(value: unknown): string {
  if (typeof value !== 'string') return ''
  return value
    .trim()
    .toLowerCase()
    .replace(/[\s_-]+/g, '')
}

function grokPersistedQuotaSnapshot(extra: Record<string, any>): Record<string, any> | undefined {
  const usage = extra.grok_usage_snapshot
  if (usage && typeof usage === 'object' && !Array.isArray(usage)) {
    return usage as Record<string, any>
  }
  const legacy = extra.grok_quota_snapshot
  if (legacy && typeof legacy === 'object' && !Array.isArray(legacy)) {
    return legacy as Record<string, any>
  }
  return undefined
}

function isGrokQuotaTimestampFresh(raw: unknown): boolean {
  const value = String(raw || '').trim()
  if (!value) return false
  const observedAt = Date.parse(value)
  if (!Number.isFinite(observedAt)) return false
  const age = Date.now() - observedAt
  return age <= GROK_QUOTA_SIGNAL_MAX_AGE_MS && age >= -GROK_QUOTA_SIGNAL_MAX_FUTURE_SKEW_MS
}

function isGrok45ResponsesQuotaModel(model: unknown): boolean {
  const value = String(model || '')
    .trim()
    .toLowerCase()
    .replace(/^(x-ai|xai)\//, '')
  return value === 'grok-4.5' || value.startsWith('grok-4.5-')
}

function grokQuotaLooksHeavy(snapshot: Record<string, any> | undefined): boolean {
  const req = Number(snapshot?.requests?.limit ?? 0)
  const tok = Number(snapshot?.tokens?.limit ?? 0)
  return req >= 8300 || tok >= 53_000_000
}

function grok45ResponsesPlanIsHeavy(snapshot: Record<string, any> | undefined): boolean {
  if (!snapshot) return false
  const hint = normalizeGrokPlanKey(snapshot.plan_from_45_responses)
  if (hint === 'supergrokheavy' && isGrokQuotaTimestampFresh(snapshot.plan_from_45_responses_at)) {
    return true
  }
  const observedAt = snapshot.last_headers_seen_at || snapshot.updated_at
  return (
    isGrok45ResponsesQuotaModel(snapshot.model) &&
    isGrokQuotaTimestampFresh(observedAt) &&
    grokQuotaLooksHeavy(snapshot)
  )
}

// JWT / unambiguous credentials outrank snapshots. SuperGrokPro is ambiguous
// (covers SuperGrok and Heavy). 8300/53M only upgrades when the window came
// from grok-4.5 Responses (or a carried 4.5 hint).
function getAccountPlanType(row: any): string | undefined {
  if (!row) return undefined
  if (row.platform === 'grok') {
    const extra = (row.extra || {}) as Record<string, any>
    const billing = extra.grok_billing_snapshot as Record<string, any> | undefined
    const usage = extra.grok_usage_snapshot as Record<string, any> | undefined
    const legacyQuota = extra.grok_quota_snapshot as Record<string, any> | undefined
    const quota = grokPersistedQuotaSnapshot(extra)
    const cred = firstNonBlankString(row.credentials?.subscription_tier)
    const credKey = normalizeGrokPlanKey(cred)
    if (credKey && credKey !== 'supergrokpro') {
      return cred
    }
    if (
      grok45ResponsesPlanIsHeavy(quota) &&
      (credKey === 'supergrokpro' ||
        normalizeGrokPlanKey(billing?.plan) === 'supergrok' ||
        normalizeGrokPlanKey(billing?.plan) === 'supergrokpro')
    ) {
      return 'SuperGrok Heavy'
    }
    if (credKey === 'supergrokpro') {
      return firstNonBlankString(billing?.plan) || 'SuperGrok'
    }
    return firstNonBlankString(
      billing?.plan,
      usage?.subscription_tier,
      legacyQuota?.subscription_tier,
      extra.subscription_tier,
      row.credentials?.plan_type,
      row.parent_plan_type
    )
  }
  return firstNonBlankString(row.credentials?.plan_type, row.parent_plan_type)
}

function getOpenAIAuthMode(row: any): string | undefined {
  if (!row || row.platform !== 'openai' || row.type !== 'oauth') return undefined
  const authMode = row.credentials?.auth_mode
  return typeof authMode === 'string' && authMode.trim() ? authMode : undefined
}

// Antigravity 订阅等级辅助函数
function getAntigravityTierFromRow(row: any): string | null {
  if (row.platform !== 'antigravity') return null
  const extra = row.extra as Record<string, unknown> | undefined
  if (!extra) return null
  const lca = extra.load_code_assist as Record<string, unknown> | undefined
  if (!lca) return null
  const paid = lca.paidTier as Record<string, unknown> | undefined
  if (paid && typeof paid.id === 'string') return paid.id
  const current = lca.currentTier as Record<string, unknown> | undefined
  if (current && typeof current.id === 'string') return current.id
  return null
}

function getAntigravityTierLabel(row: any): string | null {
  const tier = getAntigravityTierFromRow(row)
  switch (tier) {
    case 'free-tier': return t('admin.accounts.tier.free')
    case 'g1-pro-tier': return t('admin.accounts.tier.pro')
    case 'g1-ultra-tier': return t('admin.accounts.tier.ultra')
    default: return null
  }
}

// 账号显示邮箱:优先账号自身(extra/credentials),影子账号回退母账号 parent_email。
// 供名称单元格 v-if/标题/文本三处共用,避免同一回退链在模板里重复三次。
function accountDisplayEmail(row: any): string {
  return row.extra?.email_address || row.extra?.email || row.credentials?.email || row.parent_email || ''
}

function accountHomepageUrl(row: Account): string {
  if (row.type !== 'apikey' || typeof row.credentials?.base_url !== 'string') return ''
  const baseUrl = sanitizeUrl(row.credentials.base_url)
  return baseUrl ? new URL(baseUrl).origin : ''
}

type OpenAICompactBadgeState = 'active' | 'blocked' | 'auto'

function getOpenAICompactState(row: any): OpenAICompactBadgeState | null {
  if (row.platform !== 'openai' || (row.type !== 'oauth' && row.type !== 'apikey')) return null
  const extra = row.extra as Record<string, unknown> | undefined
  const mode = typeof extra?.openai_compact_mode === 'string' ? extra.openai_compact_mode : 'auto'
  if (mode === 'force_on') return 'active'
  if (mode === 'force_off') return 'blocked'
  if (typeof extra?.openai_compact_supported === 'boolean') {
    return extra.openai_compact_supported ? 'active' : 'blocked'
  }
  return 'auto'
}

function getOpenAICompactMeta(row: any): { label: string; className: string; dotClass: string } | null {
  const state = getOpenAICompactState(row)
  if (!state) return null
  switch (state) {
    case 'active':
      return {
        label: t('admin.accounts.openai.compactSupported'),
        className: 'text-emerald-600 dark:text-emerald-300',
        dotClass: 'bg-emerald-500 shadow-[0_0_0_2px_rgba(16,185,129,0.14)]'
      }
    case 'blocked':
      return {
        label: t('admin.accounts.openai.compactUnsupported'),
        className: 'text-rose-600 dark:text-rose-300',
        dotClass: 'bg-rose-500 shadow-[0_0_0_2px_rgba(244,63,94,0.14)]'
      }
    case 'auto':
      return {
        label: t('admin.accounts.openai.compactAuto'),
        className: 'text-slate-500 dark:text-slate-400',
        dotClass: 'bg-slate-300 dark:bg-slate-500'
      }
  }
}

function getOpenAICompactTitle(row: any): string {
  const extra = row.extra as Record<string, unknown> | undefined
  const checkedAt = typeof extra?.openai_compact_checked_at === 'string' ? extra.openai_compact_checked_at : ''
  const label = getOpenAICompactMeta(row)?.label || ''
  if (!checkedAt) return label
  return `${label} | ${t('admin.accounts.openai.compactLastChecked')}: ${formatDateTime(new Date(checkedAt))}`
}

function getAntigravityTierClass(row: any): string {
  const tier = getAntigravityTierFromRow(row)
  switch (tier) {
    case 'free-tier': return 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-300'
    case 'g1-pro-tier': return 'bg-gray-100 text-gray-700 dark:bg-dark-700 dark:text-gray-200'
    case 'g1-ultra-tier': return 'bg-gray-200 text-gray-800 dark:bg-dark-600 dark:text-gray-100'
    default: return ''
  }
}

// All available columns
const allColumns = computed(() => {
  const c = [
    { key: 'select', label: '', sortable: false },
    { key: 'name', label: t('admin.accounts.columns.name'), sortable: true, class: 'min-w-[12rem]' },
    { key: 'id', label: t('admin.accounts.columns.id'), sortable: true, class: 'w-20' },
    { key: 'platform_type', label: t('admin.accounts.columns.platformType'), sortable: false, class: 'min-w-[10rem]' },
    { key: 'capacity', label: t('admin.accounts.columns.capacity'), sortable: false, class: 'min-w-[11rem]' },
    { key: 'status', label: t('admin.accounts.columns.status'), sortable: true, class: 'min-w-[10rem]' },
    { key: 'schedulable', label: t('admin.accounts.columns.schedulable'), sortable: true, class: 'min-w-[7rem]' },
    { key: 'today_stats', label: t('admin.accounts.columns.todayStats'), sortable: false, class: 'min-w-[10rem]' }
  ]
  if (!authStore.isSimpleMode) {
    c.push({ key: 'groups', label: t('admin.accounts.columns.groups'), sortable: false })
  }
  c.push({ key: 'usage', label: t('admin.accounts.columns.usageWindows'), sortable: false })
  c.push(
    { key: 'proxy', label: t('admin.accounts.columns.proxy'), sortable: false },
    { key: 'priority', label: t('admin.accounts.columns.priority'), sortable: true },
    { key: 'scheduler_score', label: t('admin.accounts.columns.schedulerScore'), sortable: false },
    { key: 'rate_multiplier', label: t('admin.accounts.columns.billingRateMultiplier'), sortable: true },
    { key: 'upstream_billing_rate', label: t('admin.accounts.columns.upstreamBillingRate'), sortable: true },
    { key: 'reset_5h_at', label: t('admin.accounts.columns.reset5hAt'), sortable: true },
    { key: 'reset_7d_at', label: t('admin.accounts.columns.reset7dAt'), sortable: true },
    { key: 'last_used_at', label: t('admin.accounts.columns.lastUsed'), sortable: true },
    { key: 'created_at', label: t('admin.accounts.columns.createdAt'), sortable: true },
    { key: 'expires_at', label: t('admin.accounts.columns.expiresAt'), sortable: true },
    { key: 'notes', label: t('admin.accounts.columns.notes'), sortable: false },
    { key: 'actions', label: t('admin.accounts.columns.actions'), sortable: false }
  )
  return c
})

function formatQuotaReset(value: unknown): string {
  return typeof value === 'string' && Number.isFinite(new Date(value).getTime())
    ? formatDateTime(value)
    : '-'
}

// Columns that can be toggled (exclude select, name, and actions)
const toggleableColumns = computed(() =>
  allColumns.value.filter(col => col.key !== 'select' && col.key !== 'name' && col.key !== 'actions')
)

// Filtered columns based on visibility
const cols = computed(() =>
  allColumns.value.filter(col =>
    col.key === 'select' || col.key === 'name' || col.key === 'actions' || !hiddenColumns.has(col.key)
  )
)

const accountDetailLoading = new Set<number>()
const loadAccountDetails = async (account: Pick<AccountListItem, 'id'>): Promise<Account | null> => {
  if (accountDetailLoading.has(account.id)) return null
  accountDetailLoading.add(account.id)
  try {
    return await adminAPI.accounts.getById(account.id)
  } catch (error) {
    console.error('Failed to load account details:', error)
    appStore.showError(extractApiErrorMessage(error, t('common.error')))
    return null
  } finally {
    accountDetailLoading.delete(account.id)
  }
}

const handleEdit = async (a: AccountListItem) => {
  const account = await loadAccountDetails(a)
  if (!account) return
  edAcc.value = account
  showEdit.value = true
}
const openMenu = (a: Account, e: MouseEvent) => {
  menu.acc = a

  const target = e.currentTarget as HTMLElement
  if (target) {
    menuTrigger.value = target
    const rect = target.getBoundingClientRect()
    menuTriggerRect = rect
    const menuWidth = 200
    const padding = 8
    const viewportWidth = window.innerWidth

    let left: number
    let top: number

    if (viewportWidth < 768) {
      // 居中显示,水平位置
      left = Math.max(padding, Math.min(
        rect.left + rect.width / 2 - menuWidth / 2,
        viewportWidth - menuWidth - padding
      ))

      top = rect.bottom + 4
    } else {
      left = Math.max(padding, Math.min(
        e.clientX - menuWidth,
        viewportWidth - menuWidth - padding
      ))
      top = e.clientY
    }

    menu.pos = { top, left }
  } else {
    menuTriggerRect = null
    menu.pos = { top: e.clientY, left: e.clientX - 200 }
  }

  menu.show = true
}
const toggleSelectAllVisible = (event: Event) => {
  const target = event.target as HTMLInputElement
  toggleVisible(target.checked)
}
const handleBulkDelete = async () => {
  const accountIds = [...selIds.value]
  if (!confirm(t('admin.accounts.bulkActions.confirmDelete', { count: accountIds.length }))) return
  try {
    const result = await adminAPI.accounts.batchDelete(accountIds)
    if (result.failed > 0) {
      appStore.showError(t('admin.accounts.bulkActions.partialSuccess', {
        success: result.success,
        failed: result.failed
      }))
      setSelectedIds(result.failed_ids?.length ? result.failed_ids : accountIds)
    } else {
      appStore.showSuccess(t('admin.accounts.bulkActions.deleteSuccess', { count: result.success }))
      clearSelection()
    }
    await reload()
  } catch (error) {
    console.error('Failed to bulk delete accounts:', error)
    appStore.showError(String(error))
  }
}
const handleBulkResetStatus = async () => {
  if (!confirm(t('common.confirm'))) return
  try {
    const result = await adminAPI.accounts.batchClearError(selIds.value)
    if (result.failed > 0) {
      appStore.showError(t('admin.accounts.bulkActions.partialSuccess', { success: result.success, failed: result.failed }))
    } else {
      appStore.showSuccess(t('admin.accounts.bulkActions.resetStatusSuccess', { count: result.success }))
      clearSelection()
    }
    reload()
  } catch (error) {
    console.error('Failed to bulk reset status:', error)
    appStore.showError(String(error))
  }
}
const handleBulkRefreshToken = async () => {
  if (!confirm(t('common.confirm'))) return
  const accountIds = [...selIds.value]
  try {
    const result = await adminAPI.accounts.batchRefresh(accountIds)
    if (result.failed > 0) {
      appStore.showError(t('admin.accounts.bulkActions.partialSuccess', { success: result.success, failed: result.failed }))
      const failedIds = result.errors?.map(error => error.account_id) ?? []
      setSelectedIds(failedIds.length > 0 ? failedIds : accountIds)
    } else {
      appStore.showSuccess(t('admin.accounts.bulkActions.refreshTokenSuccess', { count: result.success }))
      clearSelection()
    }
    reload()
  } catch (error) {
    console.error('Failed to bulk refresh token:', error)
    appStore.showError(String(error))
  }
}
const handleBulkProbeUpstreamBilling = async () => {
  const accountIDs = [...selIds.value]
  if (accountIDs.length === 0) {
    appStore.showError(t('admin.accounts.upstreamBilling.noEligibleAccounts'))
    return
  }
  if (accountIDs.length > 20) {
    appStore.showError(t('admin.accounts.upstreamBilling.batchLimit'))
    return
  }
  accountIDs.forEach(id => probingUpstreamBilling.add(id))
  try {
    const results = await adminAPI.accounts.probeUpstreamBillingBatch(accountIDs)
    let patched = false
    results.forEach(result => {
      if (result.snapshot) {
        patchUpstreamBillingSnapshot(result.account_id, result.snapshot)
        patched = true
      }
    })
    if (patched) await refreshAccountsAfterUpstreamBillingProbe()
    const failed = results.filter(result => result.error).length
    if (failed > 0) {
      appStore.showError(t('admin.accounts.upstreamBilling.batchPartial', { success: results.length - failed, failed }))
    } else {
      appStore.showSuccess(t('admin.accounts.upstreamBilling.batchCompleted', { count: results.length }))
    }
  } catch (error) {
    console.error('Failed to probe upstream billing in batch:', error)
    appStore.showError(extractApiErrorMessage(error, t('admin.accounts.upstreamBilling.probeFailed')))
  } finally {
    accountIDs.forEach(id => probingUpstreamBilling.delete(id))
  }
}
const updateSchedulableInList = (accountIds: number[], schedulable: boolean) => {
  if (accountIds.length === 0) return
  const idSet = new Set(accountIds)
  accounts.value = accounts.value.map((account) => (idSet.has(account.id) ? { ...account, schedulable } : account))
  if (fleetAccounts.value.some((account) => idSet.has(account.id))) {
    fleetAccounts.value = fleetAccounts.value.map((account) => (idSet.has(account.id) ? { ...account, schedulable } : account))
  }
}
const normalizeBulkSchedulableResult = (
  result: {
    success?: number
    failed?: number
    success_ids?: number[]
    failed_ids?: number[]
    results?: Array<{ account_id: number; success: boolean }>
  },
  accountIds: number[]
) => {
  const responseSuccessIds = Array.isArray(result.success_ids) ? result.success_ids : []
  const responseFailedIds = Array.isArray(result.failed_ids) ? result.failed_ids : []
  if (responseSuccessIds.length > 0 || responseFailedIds.length > 0) {
    return {
      successIds: responseSuccessIds,
      failedIds: responseFailedIds,
      successCount: typeof result.success === 'number' ? result.success : responseSuccessIds.length,
      failedCount: typeof result.failed === 'number' ? result.failed : responseFailedIds.length,
      hasIds: true,
      hasCounts: true
    }
  }

  const results = Array.isArray(result.results) ? result.results : []
  if (results.length > 0) {
    const successIds = results.filter(item => item.success).map(item => item.account_id)
    const failedIds = results.filter(item => !item.success).map(item => item.account_id)
    return {
      successIds,
      failedIds,
      successCount: typeof result.success === 'number' ? result.success : successIds.length,
      failedCount: typeof result.failed === 'number' ? result.failed : failedIds.length,
      hasIds: true,
      hasCounts: true
    }
  }

  const hasExplicitCounts = typeof result.success === 'number' || typeof result.failed === 'number'
  const successCount = typeof result.success === 'number' ? result.success : 0
  const failedCount = typeof result.failed === 'number' ? result.failed : 0
  if (hasExplicitCounts && failedCount === 0 && successCount === accountIds.length && accountIds.length > 0) {
    return {
      successIds: accountIds,
      failedIds: [],
      successCount,
      failedCount,
      hasIds: true,
      hasCounts: true
    }
  }

  return {
    successIds: [],
    failedIds: [],
    successCount,
    failedCount,
    hasIds: false,
    hasCounts: hasExplicitCounts
  }
}
const handleBulkToggleSchedulable = async (schedulable: boolean) => {
  const accountIds = [...selIds.value]
  try {
    const result = await adminAPI.accounts.bulkUpdate(accountIds, { schedulable })
    const { successIds, failedIds, successCount, failedCount, hasIds, hasCounts } = normalizeBulkSchedulableResult(result, accountIds)
    if (!hasIds && !hasCounts) {
      appStore.showError(t('admin.accounts.bulkSchedulableResultUnknown'))
      setSelectedIds(accountIds)
      load().catch((error) => {
        console.error('Failed to refresh accounts:', error)
      })
      return
    }
    if (successIds.length > 0) {
      updateSchedulableInList(successIds, schedulable)
    }
    if (successCount > 0 && failedCount === 0) {
      const message = schedulable
        ? t('admin.accounts.bulkSchedulableEnabled', { count: successCount })
        : t('admin.accounts.bulkSchedulableDisabled', { count: successCount })
      appStore.showSuccess(message)
    }
    if (failedCount > 0) {
      const message = hasCounts || hasIds
        ? t('admin.accounts.bulkSchedulablePartial', { success: successCount, failed: failedCount })
        : t('admin.accounts.bulkSchedulableResultUnknown')
      appStore.showError(message)
      setSelectedIds(failedIds.length > 0 ? failedIds : accountIds)
    } else {
      if (hasIds) clearSelection()
      else setSelectedIds(accountIds)
    }
  } catch (error) {
    console.error('Failed to bulk toggle schedulable:', error)
    appStore.showError(extractApiErrorMessage(error, t('admin.accounts.failedToToggleSchedulable')))
  }
}
const buildBulkEditFilterSnapshot = () => {
  const rawParams = toRaw(params) as Record<string, unknown>
  const sortOrder: AccountSortOrder = rawParams.sort_order === 'desc' ? 'desc' : 'asc'
  return {
    platform: typeof rawParams.platform === 'string' ? rawParams.platform : '',
    type: typeof rawParams.type === 'string' ? rawParams.type : '',
    status: typeof rawParams.status === 'string' ? rawParams.status : '',
    group: typeof rawParams.group === 'string' ? rawParams.group : '',
    search: typeof rawParams.search === 'string' ? rawParams.search : '',
    privacy_mode: typeof rawParams.privacy_mode === 'string' ? rawParams.privacy_mode : '',
    auto_warmup: typeof rawParams.auto_warmup === 'string' ? rawParams.auto_warmup : '',
    sort_by: typeof rawParams.sort_by === 'string' ? rawParams.sort_by : '',
    sort_order: sortOrder
  }
}

const handleSelectAllResults = async () => {
  if (selectingAllResults.value || pagination.total === 0) return

  const requestVersion = ++selectionRequestVersion.value
  const filters = buildBulkEditFilterSnapshot()
  selectingAllResults.value = true
  try {
    const ids = await fetchAllAccountIds(
      (page, pageSize, requestFilters) => adminAPI.accounts.list(page, pageSize, requestFilters),
      filters
    )
    if (requestVersion !== selectionRequestVersion.value) return

    setSelectedIds(ids)
    selectedAllResultIDs.value = new Set(ids)
  } catch (error) {
    if (requestVersion !== selectionRequestVersion.value) return
    console.error('Failed to select all account results:', error)
    appStore.showError(t('admin.accounts.bulkActions.selectAllFailed'))
  } finally {
    if (requestVersion === selectionRequestVersion.value) {
      selectingAllResults.value = false
    }
  }
}

const collectSelectionMetadata = (rows: Account[]) => {
  const selectedPlatforms = Array.from(new Set(rows.map(account => account.platform)))
  const selectedTypes = Array.from(new Set(rows.map(account => account.type)))
  return { selectedPlatforms, selectedTypes }
}

const openBulkEditSelected = () => {
  bulkEditTarget.value = {
    mode: 'selected',
    accountIds: [...selIds.value],
    selectedPlatforms: [...selPlatforms.value],
    selectedTypes: [...selTypes.value]
  }
  showBulkEdit.value = true
}

const openBulkEditFiltered = async () => {
  const filters = buildBulkEditFilterSnapshot()
  const preview = await adminAPI.accounts.list(1, 100, filters)
  const { selectedPlatforms, selectedTypes } = collectSelectionMetadata(preview.items)
  bulkEditTarget.value = {
    mode: 'filtered',
    filters,
    previewCount: preview.total,
    selectedPlatforms,
    selectedTypes
  }
  showBulkEdit.value = true
}

const openBulkEditAutoWarmupEligible = async () => {
  const filters = { ...buildBulkEditFilterSnapshot(), auto_warmup: 'eligible' }
  const preview = await adminAPI.accounts.list(1, 1, filters)
  bulkEditTarget.value = {
    mode: 'filtered',
    filters,
    previewCount: preview.total,
    selectedPlatforms: ['openai'],
    selectedTypes: ['oauth']
  }
  showBulkEdit.value = true
}

// The fleet table shows every filtered row at once, so "all results" there means the visible rows.
const selectVisibleFleetRows = () => {
  selectionRequestVersion.value++
  const ids = visibleFleetRows.value.map((row) => row.account.id)
  setSelectedIds(ids)
  selectedAllResultIDs.value = new Set(ids)
}
const selectAllTargetCount = computed(() => (
  accountView.value === 'capacity' ? visibleFleetRows.value.length : pagination.total
))
const selectAllFromBar = () => {
  if (accountView.value === 'capacity') selectVisibleFleetRows()
  else void handleSelectAllResults()
}
const selectAllFromMenu = () => {
  closeAccountToolsDropdown()
  selectAllFromBar()
}
const editFilteredFromMenu = () => {
  closeAccountToolsDropdown()
  void openBulkEditFiltered()
}
const editAutoWarmupFromMenu = () => {
  closeAccountToolsDropdown()
  void openBulkEditAutoWarmupEligible()
}

const handleBulkUpdated = () => {
  showBulkEdit.value = false
  bulkEditTarget.value = null
  clearSelection()
  reload()
}
const closeImportData = () => {
  showImportData.value = false
  nextTick(() => accountToolsTriggerRef.value?.focus())
}
const handleDataImported = () => { closeImportData(); reload() }
const ACCOUNT_UNGROUPED_GROUP_QUERY_VALUE = 'ungrouped'
const ACCOUNT_PRIVACY_MODE_UNSET_QUERY_VALUE = '__unset__'
const buildAccountQueryFilters = () => ({
  platform: params.platform || '',
  type: params.type || '',
  status: params.status || '',
  group: params.group || '',
  privacy_mode: params.privacy_mode || '',
  auto_warmup: params.auto_warmup || '',
  search: params.search || '',
  sort_by: sortState.sort_by,
  sort_order: sortState.sort_order
})
const accountMatchesCurrentFilters = (account: Account) => {
  const filters = buildAccountQueryFilters()
  if (filters.platform && account.platform !== filters.platform) return false
  if (filters.type && account.type !== filters.type) return false
  if (filters.auto_warmup) {
    if (!isAutoWarmupConfigurable(account)) return false
    const enabled = account.extra?.auto_warmup_enabled === true
    if (filters.auto_warmup === 'enabled' && !enabled) return false
    if (filters.auto_warmup === 'disabled' && enabled) return false
  }
  if (filters.status) {
    const now = Date.now()
    const rateLimitResetAt = account.rate_limit_reset_at ? new Date(account.rate_limit_reset_at).getTime() : Number.NaN
    const isRateLimited = Number.isFinite(rateLimitResetAt) && rateLimitResetAt > now
    const tempUnschedUntil = account.temp_unschedulable_until ? new Date(account.temp_unschedulable_until).getTime() : Number.NaN
    const isTempUnschedulable = Number.isFinite(tempUnschedUntil) && tempUnschedUntil > now

    if (filters.status === 'active') {
      if (account.status !== 'active' || isRateLimited || isTempUnschedulable || !account.schedulable) return false
    } else if (filters.status === 'rate_limited') {
      if (account.status !== 'active' || !isRateLimited || isTempUnschedulable) return false
    } else if (filters.status === 'temp_unschedulable') {
      if (account.status !== 'active' || !isTempUnschedulable) return false
    } else if (filters.status === 'unschedulable') {
      if (account.status !== 'active' || account.schedulable || isRateLimited || isTempUnschedulable) return false
    } else if (account.status !== filters.status) {
      return false
    }
  }
  if (filters.group) {
    const groupIds = account.group_ids ?? account.groups?.map((group) => group.id) ?? []
    if (filters.group === ACCOUNT_UNGROUPED_GROUP_QUERY_VALUE) {
      if (groupIds.length > 0) return false
    } else if (!groupIds.includes(Number(filters.group))) {
      return false
    }
  }
  const privacyMode = typeof account.extra?.privacy_mode === 'string' ? account.extra.privacy_mode : ''
  if (filters.privacy_mode) {
    if (filters.privacy_mode === ACCOUNT_PRIVACY_MODE_UNSET_QUERY_VALUE) {
      if (privacyMode.trim() !== '') return false
    } else if (privacyMode !== filters.privacy_mode) {
      return false
    }
  }
  const search = String(filters.search || '').trim().toLowerCase()
  if (search && !account.name.toLowerCase().includes(search)) return false
  return true
}
const mergeRuntimeFields = (oldAccount: Account, updatedAccount: Account): Account => ({
  ...updatedAccount,
  current_concurrency: updatedAccount.current_concurrency ?? oldAccount.current_concurrency,
  current_window_cost: updatedAccount.current_window_cost ?? oldAccount.current_window_cost,
  active_sessions: updatedAccount.active_sessions ?? oldAccount.active_sessions
})

const syncPaginationAfterLocalRemoval = () => {
  const nextTotal = Math.max(0, pagination.total - 1)
  pagination.total = nextTotal
  pagination.pages = nextTotal > 0 ? Math.ceil(nextTotal / pagination.page_size) : 0

  const maxPage = Math.max(1, pagination.pages || 1)

  if (pagination.page > maxPage) {
    pagination.page = maxPage
  }
  // 行被本地移除后不立刻全量补页，改为提示用户手动同步。
  hasPendingListSync.value = nextTotal > 0
}

const patchAccountInList = (updatedAccount: Account) => {
  const index = accounts.value.findIndex(account => account.id === updatedAccount.id)
  if (index === -1) {
    void loadFleetCapacity()
    return
  }
  const mergedAccount = mergeRuntimeFields(accounts.value[index], updatedAccount)
  if (!accountMatchesCurrentFilters(mergedAccount)) {
    accounts.value = accounts.value.filter(account => account.id !== mergedAccount.id)
    syncPaginationAfterLocalRemoval()
    removeSelectedAccounts([mergedAccount.id])
    if (menu.acc?.id === mergedAccount.id) {
      menu.show = false
      menu.acc = null
    }
    void loadFleetCapacity()
    return
  }
  const nextAccounts = [...accounts.value]
  nextAccounts[index] = mergedAccount
  accounts.value = nextAccounts
  syncAccountRefs(mergedAccount)
  void loadFleetCapacity()
}
const patchUpstreamBillingSnapshot = (accountID: number, snapshot: UpstreamBillingProbeSnapshot) => {
  const account = accounts.value.find(item => item.id === accountID)
  if (!account) return
  upstreamBillingNow.value = Date.now()
  patchAccountInList({
    ...account,
    ...(typeof snapshot.synced_rate_multiplier === 'number'
      ? { rate_multiplier: snapshot.synced_rate_multiplier }
      : {}),
    extra: { ...account.extra, upstream_billing_probe: snapshot }
  })
}
const refreshAccountsAfterUpstreamBillingProbe = async () => {
  await refreshUpstreamBillingSortedList(true)
}
const handleProbeUpstreamBilling = async (account: Account) => {
  if (probingUpstreamBilling.has(account.id)) return
  probingUpstreamBilling.add(account.id)
  try {
    const result = await adminAPI.accounts.probeUpstreamBilling(account.id)
    if (result.snapshot) {
      patchUpstreamBillingSnapshot(account.id, result.snapshot)
      await refreshAccountsAfterUpstreamBillingProbe()
    }
  } catch (error) {
    console.error('Failed to probe upstream billing:', error)
    appStore.showError(extractApiErrorMessage(error, t('admin.accounts.upstreamBilling.probeFailed')))
  } finally {
    probingUpstreamBilling.delete(account.id)
  }
}
const handleAccountUpdated = (updatedAccount: Account) => {
  patchAccountInList(updatedAccount)
  enterAutoRefreshSilentWindow()
}
const formatExportTimestamp = () => {
  const now = new Date()
  const pad2 = (value: number) => String(value).padStart(2, '0')
  return `${now.getFullYear()}${pad2(now.getMonth() + 1)}${pad2(now.getDate())}${pad2(now.getHours())}${pad2(now.getMinutes())}${pad2(now.getSeconds())}`
}
const openExportDataDialog = () => {
  includeProxyOnExport.value = true
  showExportDataDialog.value = true
}
const handleExportData = async () => {
  if (exportingData.value) return
  exportingData.value = true
  try {
    const dataPayload = await accountExportStepUp.run(() => adminAPI.accounts.exportData(
      selIds.value.length > 0
        ? { ids: selIds.value, includeProxies: includeProxyOnExport.value }
        : {
            includeProxies: includeProxyOnExport.value,
            filters: buildAccountQueryFilters()
          }
    ))
    const timestamp = formatExportTimestamp()
    const filename = `sub2api-account-${timestamp}.json`
    const blob = new Blob([JSON.stringify(dataPayload, null, 2)], { type: 'application/json' })
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    link.download = filename
    link.click()
    URL.revokeObjectURL(url)
    // spark 影子账号被后端排除出备份(其凭据透传母账号、调度配置不可经凭据型导入重建);
    // 跳过非零时明确提示用户,避免「下载成功但少了账号」的静默丢失。
    if (dataPayload.skipped_shadows && dataPayload.skipped_shadows > 0) {
      appStore.showWarning(t('admin.accounts.dataExportedSkippedShadows', { count: dataPayload.skipped_shadows }))
    } else {
      appStore.showSuccess(t('admin.accounts.dataExported'))
    }
  } catch (error: any) {
    if (isStepUpCancelled(error)) {
      // 用户主动取消 step-up 验证，静默返回，不弹错误提示。
    } else if (isStepUpBlocked(error)) {
      appStore.showError(
        stepUpBlockReason(error) === 'STEP_UP_ADMIN_API_KEY_FORBIDDEN'
          ? t('stepUp.adminApiKeyForbidden')
          : t('stepUp.notEnabled')
      )
    } else {
      appStore.showError(error?.message || t('admin.accounts.dataExportFailed'))
    }
  } finally {
    exportingData.value = false
    showExportDataDialog.value = false
  }
}
const accountExportStepUp = useStepUp()
const closeTestModal = () => { showTest.value = false; testingAcc.value = null }
const closeStatsModal = () => { showStats.value = false; statsAcc.value = null }
const closeReAuthModal = () => { showReAuth.value = false; reAuthAcc.value = null }
const handleTest = async (a: AccountListItem) => {
  const account = await loadAccountDetails(a)
  if (!account) return
  testingAcc.value = account
  showTest.value = true
}
const handleViewStats = async (a: AccountListItem) => {
  const account = await loadAccountDetails(a)
  if (!account) return
  statsAcc.value = account
  showStats.value = true
}
const handleSchedule = async (a: Account) => {
  scheduleAcc.value = a
  scheduleModelOptions.value = []
  showSchedulePanel.value = true
  try {
    const models = await adminAPI.accounts.getAvailableModels(a.id)
    scheduleModelOptions.value = models.map((m: ClaudeModel) => ({ value: m.id, label: m.display_name || m.id }))
  } catch {
    scheduleModelOptions.value = []
  }
}
const closeSchedulePanel = () => { showSchedulePanel.value = false; scheduleAcc.value = null; scheduleModelOptions.value = [] }
const handleReAuth = (a: Account) => { reAuthAcc.value = a; showReAuth.value = true }
const duplicatingAccountIDs = new Set<number>()
const handleDuplicateAccount = async (a: Account) => {
  if (duplicatingAccountIDs.has(a.id)) return
  duplicatingAccountIDs.add(a.id)
  try {
    const duplicate = await adminAPI.accounts.duplicate(a.id)
    appStore.showSuccess(t('admin.accounts.duplicateSuccess', { name: duplicate.name }))
    reload()
  } catch (error: any) {
    console.error('Failed to duplicate account:', error)
    appStore.showError(error?.message || t('admin.accounts.duplicateFailed'))
  } finally {
    duplicatingAccountIDs.delete(a.id)
  }
}
const handleRefresh = async (a: Account) => {
  try {
    const result = await adminAPI.accounts.refreshCredentials(a.id)
    patchAccountInList(result.account)
    enterAutoRefreshSilentWindow()
    if (result.warning) appStore.showWarning(result.message)
  } catch (error) {
    console.error('Failed to refresh credentials:', error)
    appStore.showError(extractApiErrorMessage(error, t('admin.accounts.failedToRefresh')))
  }
}
const handleRecoverState = async (a: Account) => {
  try {
    const updated = await adminAPI.accounts.recoverState(a.id)
    patchAccountInList(updated)
    enterAutoRefreshSilentWindow()
    appStore.showSuccess(t('admin.accounts.recoverStateSuccess'))
  } catch (error: any) {
    console.error('Failed to recover account state:', error)
    appStore.showError(error?.message || t('admin.accounts.recoverStateFailed'))
  }
}
const handleResetQuota = async (a: Account) => {
  try {
    const updated = await adminAPI.accounts.resetAccountQuota(a.id)
    patchAccountInList(updated)
    enterAutoRefreshSilentWindow()
    appStore.showSuccess(t('common.success'))
  } catch (error) {
    console.error('Failed to reset quota:', error)
  }
}

const privacyResultMessageKey = (account: Account): { type: 'success' | 'error'; key: string } => {
  const mode = typeof account.extra?.privacy_mode === 'string' ? account.extra.privacy_mode : ''
  if (account.platform === 'openai') {
    switch (mode) {
      case 'training_off':
        return { type: 'success', key: 'admin.accounts.privacyTrainingOff' }
      case 'training_set_cf_blocked':
        return { type: 'error', key: 'admin.accounts.privacyCfBlocked' }
      default:
        return { type: 'error', key: 'admin.accounts.privacyFailed' }
    }
  }
  if (account.platform === 'antigravity') {
    if (mode === 'privacy_set') {
      return { type: 'success', key: 'admin.accounts.privacyAntigravitySet' }
    }
    return { type: 'error', key: 'admin.accounts.privacyAntigravityFailed' }
  }
  return { type: 'error', key: 'admin.accounts.privacyFailed' }
}

const handleSetPrivacy = async (a: Account) => {
  try {
    const updated = await adminAPI.accounts.setPrivacy(a.id)
    patchAccountInList(updated)
    enterAutoRefreshSilentWindow()
    const result = privacyResultMessageKey(updated)
    if (result.type === 'success') {
      appStore.showSuccess(t(result.key))
    } else {
      appStore.showError(t(result.key))
    }
  } catch (error: any) {
    console.error('Failed to set privacy:', error)
    appStore.showError(error?.response?.data?.message || t('admin.accounts.privacyFailed'))
  }
}
const onRevertFallback = async (a: Account) => {
  try {
    await adminAPI.accounts.revertProxyFallback(a.id)
    appStore.showSuccess(t('admin.accounts.revertProxySuccess'))
    reload()
  } catch (error: any) {
    console.error('Failed to revert proxy fallback:', error)
    appStore.showError(error?.response?.data?.message || t('admin.accounts.revertProxyFailed'))
  }
}
const handleCreateSparkShadow = (a: Account) => {
  creatingShadowAcc.value = a
  showCreateShadowDialog.value = true
}
const confirmCreateSparkShadow = async () => {
  const a = creatingShadowAcc.value
  if (!a) return
  try {
    await adminAPI.accounts.createSparkShadow(a.id, { name: `${a.name} (Spark)` })
    showCreateShadowDialog.value = false
    creatingShadowAcc.value = null
    appStore.showSuccess(t('admin.accounts.createSparkShadowSuccess'))
    reload()
  } catch (error: any) {
    console.error('Failed to create spark shadow:', error)
    appStore.showError(error?.response?.data?.message || t('admin.accounts.createSparkShadowFailed'))
  }
}
const handleDelete = (a: Account) => {
  if (menu.show) menuTrigger.value?.focus()
  deletingAcc.value = a
  showDeleteDialog.value = true
}
const confirmDelete = async () => {
  const account = deletingAcc.value
  if (!account) return
  try {
    await adminAPI.accounts.delete(account.id)
    showDeleteDialog.value = false
    deletingAcc.value = null
    appStore.showSuccess(t('admin.accounts.bulkActions.deleteSuccess', { count: 1 }))
    await reload()
  } catch (error) {
    console.error('Failed to delete account:', error)
    appStore.showError(extractApiErrorMessage(error, t('admin.accounts.failedToDelete')))
  }
}
const handleToggleSchedulable = async (a: Account) => {
  const nextSchedulable = !a.schedulable
  togglingSchedulable.value = a.id
  try {
    const updated = await adminAPI.accounts.setSchedulable(a.id, nextSchedulable)
    updateSchedulableInList([a.id], updated?.schedulable ?? nextSchedulable)
    enterAutoRefreshSilentWindow()
  } catch (error) {
    console.error('Failed to toggle schedulable:', error)
    appStore.showError(extractApiErrorMessage(error, t('admin.accounts.failedToToggleSchedulable')))
  } finally {
    togglingSchedulable.value = null
  }
}
const handleShowTempUnsched = (a: Account) => { tempUnschedAcc.value = a; showTempUnsched.value = true }
const handleTempUnschedReset = async (updated: Account) => {
  showTempUnsched.value = false
  tempUnschedAcc.value = null
  patchAccountInList(updated)
  enterAutoRefreshSilentWindow()
}
// Account drawer: opened from a fleet row or a `?account=<id>` deep link.
const drawerAccountId = ref<number | null>(null)
const drawerFallbackAccount = ref<Account | null>(null)
const drawerRow = computed(() => {
  const id = drawerAccountId.value
  if (id === null) return null
  const fleetRow = allFleetRows.value.find((row) => row.account.id === id)
  if (fleetRow) return fleetRow
  const account = accounts.value.find((row) => row.id === id)
    ?? (drawerFallbackAccount.value?.id === id ? drawerFallbackAccount.value : null)
  if (!account) return null
  const key = String(id)
  return buildFleetRow(account, usageBatchByAccountId.value[key], fleetErrorsByAccountId.value[key], todayFor(id), fleetNow.value)
})
const openDrawer = (account: Account) => {
  menu.show = false
  drawerAccountId.value = account.id
}
const closeDrawer = () => {
  drawerAccountId.value = null
  if (route && firstQueryValue(route.query.account) !== undefined && router) {
    void router.replace({ query: { ...route.query, account: undefined } })
  }
}

// Modals sit below the drawer, so actions that open one close the drawer first.
const DRAWER_EXIT_MS = 340
const afterDrawer = (run: () => unknown) => {
  if (drawerAccountId.value === null) {
    run()
    return
  }
  closeDrawer()
  setTimeout(run, DRAWER_EXIT_MS)
}
const viaDrawer = (handler: (account: Account) => unknown) => (account: Account) => afterDrawer(() => handler(account))
const menuActions = {
  test: viaDrawer(handleTest),
  stats: viaDrawer(handleViewStats),
  schedule: viaDrawer(handleSchedule),
  reauth: viaDrawer(handleReAuth),
  createSparkShadow: viaDrawer(handleCreateSparkShadow),
  delete: viaDrawer(handleDelete),
}
const withDrawerAccount = (handler: (account: Account) => unknown) => () => {
  const account = drawerRow.value?.account
  if (account) handler(account)
}
const drawerActions = {
  test: withDrawerAccount(menuActions.test),
  reauth: withDrawerAccount(menuActions.reauth),
  edit: withDrawerAccount(viaDrawer(handleEdit)),
  stats: withDrawerAccount(menuActions.stats),
  tempUnsched: withDrawerAccount(viaDrawer(handleShowTempUnsched)),
  refreshUsage: withDrawerAccount((account) => queueBatchedUsage(account, { force: true })),
  toggleSchedulable: withDrawerAccount(handleToggleSchedulable),
  revertFallback: withDrawerAccount(onRevertFallback),
  more: (event: MouseEvent) => {
    const account = drawerRow.value?.account
    if (account) openMenu(account, event)
  },
}

const routeAccountId = () => {
  const id = Number(firstQueryValue(route?.query.account))
  return Number.isInteger(id) && id > 0 ? id : null
}
const pendingDeepLinkAccountId = ref<number | null>(routeAccountId())
const openDeepLinkedAccount = async () => {
  const id = pendingDeepLinkAccountId.value
  if (id === null) return
  if (drawerAccountId.value === id) {
    pendingDeepLinkAccountId.value = null
    return
  }
  const known = fleetAccounts.value.find((account) => account.id === id) ?? accounts.value.find((account) => account.id === id)
  if (known) {
    pendingDeepLinkAccountId.value = null
    openDrawer(known)
    return
  }
  // Wait for the first loads; then fall back to the account itself (it may be filtered out).
  if (loading.value || fleetLoading.value || !fleetLoadedOnce.value) return
  pendingDeepLinkAccountId.value = null
  const account = await loadAccountDetails({ id })
  if (!account) return
  drawerFallbackAccount.value = account
  openDrawer(account)
}
watch(() => firstQueryValue(route?.query.account), () => {
  pendingDeepLinkAccountId.value = routeAccountId()
  void openDeepLinkedAccount()
})
watch(() => [loading.value, fleetLoading.value, fleetLoadedOnce.value] as const, () => {
  void openDeepLinkedAccount()
})
watch(() => firstQueryValue(route?.query.search), (value) => {
  const search = typeof value === 'string' ? value : ''
  if (search === (params.search ?? '')) return
  params.search = search
  debouncedReload()
})

const formatExpiresAt = (value: number | null) => {
  if (!value) return '-'
  return formatDateTime(
    new Date(value * 1000),
    {
      year: 'numeric',
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
      hour12: false
    },
    'sv-SE'
  )
}
const isExpired = (value: number | null) => {
  if (!value) return false
  return value * 1000 <= Date.now()
}
// 所绑定代理的有效期(逻辑同 /admin/proxies,见 utils/proxyExpiry)
const proxyExpiryBadge = (p: AccountProxy): string => proxyExpiryBadgeClass(p.expires_at, p.status)
const proxyExpiryText = (p: AccountProxy): string => {
  const { key, params } = proxyExpiryLabelKey(p.expires_at, p.status)
  return params ? t(key, params) : t(key)
}

// 表格滚动时关闭行操作菜单，并让顶部工具菜单继续贴紧触发按钮。
const handleScroll = (event: Event) => {
  if (event.target instanceof Element && event.target.closest('.action-menu-content')) return
  if (menu.show) {
    const rect = menuTrigger.value?.getBoundingClientRect()
    // A scroll queued before opening must not dismiss a menu whose trigger has not moved.
    if (!rect || !menuTriggerRect || rect.top !== menuTriggerRect.top || rect.left !== menuTriggerRect.left) menu.show = false
  }
  if (showAccountToolsDropdown.value) updateAccountToolsDropdownPosition()
}

const handleViewportResize = () => {
  if (showAccountToolsDropdown.value) updateAccountToolsDropdownPosition()
}

// 点击外部关闭顶部下拉菜单
const handleClickOutside = (event: MouseEvent) => {
  const target = event.target as HTMLElement
  if (accountToolsDropdownRef.value && !accountToolsDropdownRef.value.contains(target)) {
    showAccountToolsDropdown.value = false
  }
  if (autoRefreshDropdownRef.value && !autoRefreshDropdownRef.value.contains(target)) {
    showAutoRefreshDropdown.value = false
  }
}

const handleDropdownEscape = (event: KeyboardEvent) => {
  if (event.key !== 'Escape') return
  if (showAccountToolsDropdown.value) {
    showAccountToolsDropdown.value = false
    accountToolsTriggerRef.value?.focus()
  }
  if (showAutoRefreshDropdown.value) {
    showAutoRefreshDropdown.value = false
    autoRefreshTriggerRef.value?.focus()
  }
}

onMounted(async () => {
  autoRefreshLastAttemptAt.value = Date.now()

  load()
  loadUpstreamBillingProbeGlobalState()
  const settingsRequest = adminAPI.settings?.getSettings?.() ?? Promise.resolve(null)
  const [proxiesResult, groupsResult, settingsResult] = await Promise.allSettled([
    adminAPI.proxies.getAll(),
    adminAPI.groups.getAll(),
    settingsRequest
  ])
  if (disposed) return
  if (proxiesResult.status === 'fulfilled') {
    proxies.value = proxiesResult.value
  } else {
    console.error('Failed to load proxies:', proxiesResult.reason)
  }
  if (groupsResult.status === 'fulfilled') {
    groups.value = groupsResult.value
  } else {
    console.error('Failed to load groups:', groupsResult.reason)
  }
  if (settingsResult.status === 'fulfilled') {
    if (settingsResult.value) {
      globalAutoWarmupEnabled.value = settingsResult.value.openai_auto_warmup_enabled === true
    }
  } else {
    console.error('Failed to load Auto Warm-up setting:', settingsResult.reason)
  }
  window.addEventListener('scroll', handleScroll, true)
  window.addEventListener('resize', handleViewportResize)
  document.addEventListener('click', handleClickOutside)
  document.addEventListener('keydown', handleDropdownEscape)
  document.addEventListener('visibilitychange', handleVisibilityChange)

  if (autoRefreshEnabled.value) {
    autoRefreshCountdown.value = autoRefreshIntervalSeconds.value
    resumeAutoRefresh()
  } else {
    pauseAutoRefresh()
  }
})

onUnmounted(() => {
  disposed = true
  autoRefreshController?.abort()
  pauseAutoRefresh()
  fleetLoadSeq += 1
  upstreamBillingRateAbortController?.abort()
  if (usageBatchFlushTimer !== null) {
    clearTimeout(usageBatchFlushTimer)
    usageBatchFlushTimer = null
  }
  pendingUsageBatchIds.clear()
  window.removeEventListener('scroll', handleScroll, true)
  window.removeEventListener('resize', handleViewportResize)
  document.removeEventListener('click', handleClickOutside)
  document.removeEventListener('keydown', handleDropdownEscape)
  document.removeEventListener('visibilitychange', handleVisibilityChange)

})
</script>

<style scoped>
.operator-accounts-layout {
  min-width: 0;
  /* A live sort can move the browser's anchor row to the top of the list. */
  overflow-anchor: none;
}

.acct-toolbar {
  position: relative;
  z-index: 5;
}

.acct-status-seg {
  flex: 0 0 auto;
}

.acct-status-seg button,
.acct-view-tabs button {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
  transition:
    background-color var(--operator-duration-fast) var(--operator-ease-out),
    color var(--operator-duration-fast) var(--operator-ease-out),
    transform 120ms var(--operator-ease-out);
}

.acct-status-seg button {
  height: 1.875rem;
}

.acct-status-seg button:active,
.acct-view-tabs button:active {
  transform: scale(0.95);
}

.acct-status-seg .ui-dot {
  width: 0.375rem;
  height: 0.375rem;
  box-shadow: none;
}

.acct-seg-count {
  color: var(--operator-subtle-foreground);
  font-size: 0.6875rem;
  font-variant-numeric: tabular-nums;
}

.acct-status-seg button[aria-pressed='true'] .acct-seg-count {
  color: var(--operator-muted-foreground);
}

.acct-view-tabs button {
  width: 2.125rem;
  height: 1.875rem;
  justify-content: center;
  padding: 0;
}

.acct-view-tabs button[aria-selected='true'] {
  background: var(--operator-card);
  box-shadow: var(--operator-shadow-xs), 0 0 0 1px var(--operator-border-strong);
  color: var(--operator-foreground);
}

.acct-view-tabs button:focus-visible {
  position: relative;
  z-index: 1;
  outline: 2px solid var(--operator-focus);
  outline-offset: 2px;
}

.acct-auto-refresh {
  min-width: 1.75rem;
  gap: 0.3125rem;
  padding: 0 0.4375rem;
  border-left: 1px solid var(--operator-border);
}

.acct-auto-refresh.is-on {
  color: var(--operator-accent-text);
}

.acct-live-dot {
  width: 0.375rem;
  height: 0.375rem;
  border-radius: 999px;
  background: var(--operator-accent);
  animation: acct-live 1.6s ease-in-out infinite;
}

.acct-countdown {
  min-width: 1.5rem;
  font-size: 0.75rem;
  font-variant-numeric: tabular-nums;
  text-align: left;
}

@keyframes acct-live {
  0%, 100% { opacity: 1; }
  50% { opacity: 0.35; }
}

.acct-more-trigger {
  width: 2.25rem;
  height: 2.25rem;
  padding: 0;
}

.acct-pending {
  display: flex;
  align-items: center;
  gap: 0.625rem;
  padding: 0.5rem 0.5rem 0.5rem 0.875rem;
  border-radius: var(--operator-radius-lg);
  background: var(--operator-warning-soft);
  color: var(--operator-warning);
  font-size: 0.8125rem;
}

.acct-pending > span {
  color: var(--operator-foreground);
}

.acct-card {
  overflow: hidden;
}

.operator-table-row-action:focus-visible,
.operator-scheduling-switch:focus-visible {
  outline: 2px solid var(--operator-focus);
  outline-offset: 2px;
}

.operator-account-technical-view {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: 1rem;
}

.operator-account-technical-shell {
  overflow: hidden;
  border: 1px solid var(--operator-border);
  border-radius: var(--operator-radius-lg);
  background: var(--operator-card);
  box-shadow: var(--operator-shadow-xs);
}

.acct-card :deep(.fleet-wrap),
.operator-account-technical-shell :deep(.table-wrapper) {
  overflow-anchor: none;
}

.operator-account-technical-shell :deep(.table-wrapper) {
  border: 0;
  border-radius: 0;
  box-shadow: none;
}

.operator-account-technical-shell :deep(.table-header),
.operator-account-technical-shell :deep(.sticky-header-cell) {
  background: var(--operator-card);
}

.operator-account-technical-shell :deep(.table-wrapper > table > :not([hidden]) ~ :not([hidden])),
.operator-account-technical-shell :deep(.table-body > :not([hidden]) ~ :not([hidden])) {
  border-color: var(--operator-border-subtle) !important;
}

.operator-account-technical-shell :deep(th[aria-sort="ascending"]),
.operator-account-technical-shell :deep(th[aria-sort="descending"]) {
  color: var(--operator-foreground);
}

.operator-account-routing-groups :deep(.group-badge),
.operator-account-routing-groups :deep(button) {
  background: var(--operator-muted) !important;
  color: var(--operator-muted-foreground) !important;
}

.operator-account-table {
  min-height: 28rem;
  max-height: calc(100vh - 15rem);
}

.operator-account-pagination {
  border-top: 1px solid var(--operator-border);
}

.operator-scheduling-switch {
  width: 2.5rem;
  height: 1.5rem;
  background: var(--operator-track);
}

.operator-scheduling-switch.is-enabled {
  background: var(--operator-switch-on);
}

.operator-scheduling-switch.is-enabled:hover {
  background: color-mix(in srgb, var(--operator-switch-on) 88%, black);
}

.operator-scheduling-switch.is-disabled:hover {
  background: color-mix(in oklch, var(--operator-track) 82%, var(--operator-foreground));
}

.operator-scheduling-switch > span {
  width: 1.25rem;
  height: 1.25rem;
  transform: translateX(0);
}

.operator-scheduling-switch[aria-checked="true"] > span {
  transform: translateX(1rem);
}

.operator-table-row-action {
  display: inline-flex;
  width: 2rem;
  height: 2rem;
  align-items: center;
  justify-content: center;
  border-radius: var(--operator-radius);
  color: var(--operator-muted-foreground);
  transition: background-color 150ms ease, color 150ms ease;
}

.operator-table-row-action:hover {
  background: var(--operator-muted);
  color: var(--operator-foreground);
}

.operator-table-row-action.is-danger:hover {
  background: color-mix(in oklch, var(--operator-destructive) 9%, transparent);
  color: var(--operator-destructive);
}

.account-tools-menu-label {
  padding: 0.375rem 0.625rem 0.25rem;
  color: var(--operator-subtle-foreground);
  font-size: 0.6875rem;
  font-weight: 600;
  letter-spacing: 0.04em;
  text-transform: uppercase;
}

.account-tools-menu-item {
  @apply flex w-full items-center gap-2.5 rounded-md px-2.5 text-sm transition-colors;
  min-height: 2.25rem;
}

.account-tools-menu-item:disabled {
  cursor: not-allowed;
  opacity: 0.5;
}

.account-tools-menu-icon {
  flex: 0 0 auto;
  color: var(--operator-muted-foreground);
}

.operator-menu-count {
  background: var(--operator-muted);
  color: var(--operator-foreground);
  font-variant-numeric: tabular-nums;
}

@media (max-width: 640px) {
  .acct-toolbar > .ui-grow {
    display: none;
  }

  .acct-status-seg {
    width: 100%;
    overflow-x: auto;
    scrollbar-width: none;
  }

  .acct-status-seg button {
    flex: 1 0 auto;
    justify-content: center;
    padding: 0 0.5rem;
  }
}
</style>
