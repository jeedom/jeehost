package deploy

import "slices"

// serviceActionsRequiringConfirmation interrupt or replace a service's
// containers; the web and machine APIs both require confirm:true for them.
var serviceActionsRequiringConfirmation = []string{"remove", "update", "recreate", "configure", "revert"}

// ServiceActionRequiresConfirmation is shared by the web and machine routes.
func ServiceActionRequiresConfirmation(action string) bool {
	return slices.Contains(serviceActionsRequiringConfirmation, action)
}
