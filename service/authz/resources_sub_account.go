package authz

const (
	ResourceSubAccount = "sub_account"

	ActionManage = "manage"
)

// SubAccountManage lets a top-level supplier admin create and manage login
// accounts for its own suppliers. Root grants it per supplier.
var SubAccountManage = Permission{Resource: ResourceSubAccount, Action: ActionManage}

func init() {
	RegisterResource(ResourceDefinition{
		Resource: ResourceSubAccount,
		LabelKey: "Supplier Sub-accounts",
		Actions: []ActionDefinition{{
			Action:         ActionManage,
			LabelKey:       "Manage sub-accounts",
			DescriptionKey: "Create sub-accounts for your own suppliers, reset their passwords, and disable or delete them.",
		}},
	})
}
