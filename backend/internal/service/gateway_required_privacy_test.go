//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

type switchedOffRepo struct {
	mockAccountRepoForPlatform
	switchedOff []int64
}

func (r *switchedOffRepo) SetError(_ context.Context, id int64, _ string) error {
	r.switchedOff = append(r.switchedOff, id)
	return nil
}

// The scheduler works with short copies of the accounts. They do not say whether privacy is set.
func TestRequiredPrivacy_OnlySwitchesOffAccountsWithoutIt(t *testing.T) {
	groupID := int64(1)
	for _, platform := range []string{PlatformAntigravity, PlatformAnthropic} { // alone, and mixed into a Claude group
		for name, routing := range map[string]map[string][]int64{"": nil, " with model routing": {"claude-sonnet-4-5": {1, 2}}} {
			t.Run(platform+name, func(t *testing.T) {
				repo := &switchedOffRepo{mockAccountRepoForPlatform: mockAccountRepoForPlatform{accountsByID: map[int64]*Account{}}}
				for id, privacy := range map[int64]string{1: AntigravityPrivacySet, 2: AntigravityPrivacyFailed} {
					stored := Account{ID: id, Platform: PlatformAntigravity, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true, Priority: int(id),
						AccountGroups: []AccountGroup{{GroupID: groupID}}, Extra: map[string]any{"mixed_scheduling": true, "privacy_mode": privacy}}
					short := stored
					short.Extra = map[string]any{"mixed_scheduling": true}
					repo.accountsByID[id] = &stored
					repo.accounts = append(repo.accounts, short)
				}
				group := &Group{ID: groupID, Name: "private", Platform: platform, Status: StatusActive, Hydrated: true, RequirePrivacySet: true,
					ModelRoutingEnabled: routing != nil, ModelRouting: routing}
				svc := &GatewayService{accountRepo: repo, cache: &mockGatewayCacheForPlatform{}, cfg: testConfig(),
					groupRepo: &mockGroupRepoForGateway{groups: map[int64]*Group{groupID: group}}}

				selected, err := svc.SelectAccountForModel(context.Background(), &groupID, "", "claude-sonnet-4-5")

				require.NoError(t, err)
				require.Equal(t, int64(1), selected.ID)
				require.Equal(t, []int64{2}, repo.switchedOff)
			})
		}
	}
}
