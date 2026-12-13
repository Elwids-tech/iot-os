// Package php holds the PHP class names the database stores: a row that can belong to
// more than one kind of thing names its owner's class in a `*_type` column, and the
// PHP application wrote those names (spec 041, research R12). The Go application
// reads and writes the same text.
package php

// The classes this build reads or writes by name.
const (
	User = `App\Domain\Shared\Models\User`
	// Organization is named in the answer to a path that names no organization.
	Organization = `App\Domain\Shared\Models\Organization`
	// Device is named in the answer to a path that names no device.
	Device = `App\Domain\Devices\Models\Device`
	// Dashboard is named in the answer to a path that names no dashboard.
	Dashboard = `App\Domain\Dashboards\Models\Dashboard`
	// Role is the subject of an organization role's audit events.
	Role = `App\Domain\Authorization\Models\Role`
	// OrganizationInvitation is the subject of an invitation's audit events.
	OrganizationInvitation = `App\Domain\Administration\Models\OrganizationInvitation`
)

// Classes is every name in the table, for the test that compares it with what the
// database holds.
var Classes = []string{User, Organization, Device, Dashboard, Role, OrganizationInvitation}

// DeviceOutbox is named in the answer to a path that names no outbox row. The database
// never stores it, so it is not in Classes.
const DeviceOutbox = `App\Domain\Devices\Models\DeviceOutbox`

// Passkey is named in the answer to a path that names no passkey. The database never
// stores it, so it is not in Classes.
const Passkey = `Laravel\Passkeys\Passkey`

// DeviceAdapter is named in the answer to a report about no adapter of the tenant's.
// The database never stores it, so it is not in Classes.
const DeviceAdapter = `App\Domain\DeviceAdapters\Models\DeviceAdapter`

// DiscoveryCandidate is a source a gateway reported.
const DiscoveryCandidate = `App\Domain\Devices\Models\DiscoveryCandidate`

// DeviceCommand is named in the answer to a path that names no command. The database
// never stores it, so it is not in Classes.
const DeviceCommand = `App\Domain\Devices\Models\DeviceCommand`

// Alert is named in the answer to a path that names no alert. The database never
// stores it, so it is not in Classes.
const Alert = `App\Domain\Automation\Models\Alert`

// Workflow is named in the answer to a path that names no automation.
const Workflow = `App\Domain\Automation\Models\Workflow`

// Deployment is named when a path names no deployment of its automation.
const Deployment = `App\Domain\Automation\Models\Deployment`

// DashboardRevision is named in the answer to a path that names no kept version of a
// dashboard. The database never stores it, so it is not in Classes.
const DashboardRevision = `App\Domain\Dashboards\Models\DashboardRevision`

// IntegrationApplication is named in the answer to a path that names no application.
// The database stores it as a token's owner, which the integrations package names.
const IntegrationApplication = `App\Domain\Integrations\Models\IntegrationApplication`

// Ticket and TicketAttachment are named in the answer to a path that names no support
// ticket, or no attachment of one (spec 015).
const (
	Ticket           = `App\Domain\Support\Models\Ticket`
	TicketAttachment = `App\Domain\Support\Models\TicketAttachment`
)

// The data source records a path names (spec 041, T065).
const (
	AdapterConnection = `App\Domain\DeviceAdapters\Models\AdapterConnection`
	AdapterCandidate  = `App\Domain\DeviceAdapters\Models\AdapterCandidate`
	AdapterCredential = `App\Domain\DeviceAdapters\Models\AdapterCredential`
	AdapterProposal   = `App\Domain\DeviceAdapters\Models\AdapterProposal`
	AdapterRevision   = `App\Domain\DeviceAdapters\Models\AdapterRevision`
	WebhookSecret     = `App\Domain\DeviceAdapters\Models\WebhookSecret`
)
