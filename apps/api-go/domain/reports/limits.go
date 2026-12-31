package reports

import "time"

// What a report may hold (spec 046, research R15). None is a limit of a plan: they keep a
// report readable and its calculation from slowing down live monitoring. A refusal names the
// limit it met.
const (
	maxTitle, maxSubtitle, maxAudience = 120, 160, 80
	maxName                            = 80

	maxPages       = 20
	maxFigures     = 4
	maxColumns     = 4
	maxSeries      = 4
	maxDevices     = 30
	maxMeasures    = 6
	maxReadings    = 60
	maxGroups      = 10
	maxTargets     = 40
	maxActions     = 10
	maxListed      = 20
	defaultListed  = 5
	maxTimedRows   = 4
	leastSlices    = 2
	maxSlices      = 12
	maxChartPoints = 400

	maxMessage, maxBody                       = 160, 1200
	maxWhat, maxWho, maxNote, maxDecision     = 200, 80, 80, 500
	maxReports, maxDrafts                     = 200, 12
	maxIssued, maxIssuedDays                  = 260, 800
	keptRevisions                             = 50
	oneVersion                                = 10 * time.Minute
	defaultPerPage, maxPerPage, longestSearch = 25, 100, 255
)
