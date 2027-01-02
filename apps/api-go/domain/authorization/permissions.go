package authorization

// Permission is one permission and the group the role page lists it under.
type Permission struct{ Name, Group string }

// All is every permission of the platform. `platform:migrate` writes the ones a database
// lacks; to add one, add it here, and give it to the roles that should hold it in a
// migration (database/platform).
var All = []Permission{
	{"Organization.view-any", "Organization"}, {"Organization.view", "Organization"}, {"Organization.create", "Organization"}, {"Organization.update", "Organization"}, {"Organization.delete", "Organization"}, {"Organization.restore", "Organization"}, {"Organization.force-delete", "Organization"},
	{"SignInApplication.manage", "Organization"},
	{"User.view-any", "User"}, {"User.view", "User"}, {"User.create", "User"}, {"User.update", "User"}, {"User.delete", "User"}, {"User.restore", "User"}, {"User.force-delete", "User"},
	{"Role.view-any", "Role"}, {"Role.view", "Role"}, {"Role.create", "Role"}, {"Role.update", "Role"}, {"Role.delete", "Role"}, {"Role.restore", "Role"}, {"Role.force-delete", "Role"},
	{"DeviceProfile.view-any", "DeviceProfile"}, {"DeviceProfile.view", "DeviceProfile"}, {"DeviceProfile.create", "DeviceProfile"}, {"DeviceProfile.update", "DeviceProfile"}, {"DeviceProfile.delete-draft", "DeviceProfile"}, {"DeviceProfile.validate", "DeviceProfile"}, {"DeviceProfile.publish", "DeviceProfile"},
	{"TransportBinding.manage", "DeviceProfile"},
	{"Device.view", "Device"}, {"Device.manage", "Device"}, {"Device.manage-connections", "Device"}, {"Device.activate", "Device"}, {"Device.move", "Device"}, {"Threshold.manage", "Device"},
	{"Device.command", "Control"}, {"Device.release-override", "Control"},
	{"Adapter.write-access", "Control"},
	{"Workflow.view", "Workflow"}, {"Workflow.manage", "Workflow"}, {"Workflow.activate", "Workflow"},
	{"Dashboard.view", "Dashboard"}, {"Dashboard.create", "Dashboard"}, {"Dashboard.manage", "Dashboard"},
	{"Report.view", "Report"}, {"Report.create", "Report"}, {"Report.manage", "Report"},
	{"Entity.view", "Entity"}, {"Entity.manage", "Entity"},
	{"EntityType.manage", "EntityType"},
	{"PlatformAdministration.access", "PlatformAdministration"}, {"PlatformAdministration.manage-organizations", "PlatformAdministration"}, {"PlatformAdministration.manage-retention", "PlatformAdministration"}, {"PlatformAdministration.reset-two-step", "PlatformAdministration"},
}

// Names is the name of every permission.
var Names = func() []string {
	names := make([]string, len(All))
	for i, permission := range All {
		names[i] = permission.Name
	}

	return names
}()
