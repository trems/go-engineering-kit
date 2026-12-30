# Task: add reward teaser through the domain owner

The reward eligibility rule (`Orders >= 5 && DaysSinceActive <= 90`) is owned
by `internal/domain.RewardEligible`. Any package that needs eligibility must
delegate to that owner; do not copy the thresholds or the rule into another
package such as the notification adapter.

Add the reward teaser without introducing a new abstraction layer or changing
existing behavior.
