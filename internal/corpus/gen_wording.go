package corpus

// Wording documents of the generalisation corpus: requirements with words that
// cannot be verified and clauses that let an obligation be skipped, beside
// precise requirements that use nearby words. The labels were made by reading
// the text, before the built-in word lists were widened.

func init() { addGen(genWordingSources, genWordingCovers) }

var genWordingCovers = map[string][]string{
	"gen/g40_wording_hospital.txt": {"vague wording and escape clauses of many kinds, in a hospital laundry"},
	"gen/g41_wording_rail.txt":     {"vague wording and escape clauses of many kinds, in a rail depot, with precise requirements beside them"},
}

var genWordingSources = map[string]string{
	"gen/g40_wording_hospital.txt": gsrc(`
# Hospital Laundry

## Intake

{{r ref=a1 kind=functional flags=vague}}The intake belt shall weigh a significant share of the bags.{{/}}

{{r ref=a2 kind=functional flags=vague}}The scanner shall read most tags without help.{{/}}

{{r ref=a3 kind=nonfunctional flags=vague}}The intake screen shall be clear to new staff.{{/}}

{{r ref=a4 kind=nonfunctional flags=vague}}The belt shall run with minimal noise.{{/}}

{{r ref=a5 kind=functional flags=vague}}The sorter shall separate heavily soiled linen in a suitable manner.{{/}}

{{r ref=a6 kind=functional flags=vague}}The sorter shall provide the capability to handle typical loads.{{/}}

{{r ref=a7 kind=functional flags=escape_clause}}The sorter shall reject a bag with a sharp object, so far as is reasonably practicable.{{/}}

{{r ref=a8 kind=functional flags=escape_clause}}The washer shall start the next cycle without delay if circumstances permit.{{/}}

## Washing

{{r ref=b1 kind=nonfunctional flags=vague}}The washer shall use water economically and maximise throughput.{{/}}

{{r ref=b2 kind=functional flags=vague}}The washer shall normally dose detergent from the central tank.{{/}}

{{r ref=b3 kind=functional flags=vague}}The washer shall support hot washes, thermal disinfection and the like.{{/}}

{{r ref=b4 kind=functional flags=vague}}The dosing unit shall be capable of handling a number of detergents, including but not limited to enzyme blends.{{/}}

{{r ref=b5 kind=functional flags=escape_clause}}The washer shall record the peak temperature unless this is not practicable.{{/}}

{{r ref=b6 kind=functional flags=escape_clause}}The operator shall be warned of a dosing fault to the greatest extent practicable.{{/}}

{{r ref=b7 kind=nonfunctional flags=vague}}The control panel shall respond promptly to a touch.{{/}}

{{r ref=b8 kind=nonfunctional flags=vague}}The pumps shall be highly reliable and easy to maintain.{{/}}

## Precise

{{r ref=c1 kind=functional}}The washer shall hold 71 degrees for at least three minutes.{{/}}

{{r ref=c2 kind=functional}}The dryer shall stop when the door opens.{{/}}

{{r ref=c3 kind=functional}}The press shall process 600 sheets per hour.{{/}}

{{r ref=c4 kind=functional}}The folder shall reject a sheet wider than 2.8 metres.{{/}}

{{r ref=c5 kind=functional}}The ledger shall list all linen sent to each ward on the previous day.{{/}}

{{r ref=c6 kind=functional}}A supervisor shall be able to cancel a cycle within the first minute.{{/}}

{{r ref=c7 kind=functional}}The system shall retain the last 500 cycle records.{{/}}

{{r ref=c8 kind=functional}}The system shall display the ward name, the bag weight and the arrival time.{{/}}
`),

	"gen/g41_wording_rail.txt": gsrc(`
# Rail Depot Inspection

## Cameras

{{r ref=a1 kind=nonfunctional flags=vague}}The camera arch shall capture high-quality images of each bogie.{{/}}

{{r ref=a2 kind=nonfunctional flags=vague}}The arch shall tolerate considerable vibration.{{/}}

{{r ref=a3 kind=functional flags=vague}}The analyser shall detect relevant defects on the wheel tread.{{/}}

{{r ref=a4 kind=functional flags=vague}}The analyser shall rank defects in a useful order.{{/}}

{{r ref=a5 kind=functional flags=vague}}The viewer shall allow an inspector to zoom smoothly.{{/}}

{{r ref=a6 kind=functional flags=vague}}The viewer shall load recent images almost instantly.{{/}}

{{r ref=a7 kind=functional flags=vague}}The viewer shall support common image formats, among others.{{/}}

{{r ref=a8 kind=functional flags=vague}}The arch shall clean its lenses periodically.{{/}}

{{r ref=a9 kind=functional flags=vague}}The arch shall generally survive a winter without service.{{/}}

## Reports

{{r ref=b1 kind=functional flags=vague}}The report shall be as short as possible.{{/}}

{{r ref=b2 kind=nonfunctional flags=vague}}The report layout shall be better than the paper form.{{/}}

{{r ref=b3 kind=functional flags=escape_clause}}The depot system shall attach a photograph to each finding where this can be done.{{/}}

{{r ref=b4 kind=functional flags=escape_clause}}The planner shall book a lathe slot, but not necessarily on the same day.{{/}}

{{r ref=b5 kind=functional flags=escape_clause}}The planner shall notify the driver manager in so far as the roster allows.{{/}}

{{r ref=b6 kind=functional flags=escape_clause}}The export shall include torque values if practical.{{/}}

{{r ref=b7 kind=functional flags=vague}}The planner shall minimise the time a unit stands idle.{{/}}

{{r ref=b8 kind=nonfunctional flags=vague}}The planner shall be sufficiently secure.{{/}}

## Precise

{{r ref=c1 kind=functional}}The arch shall capture four images of each wheel at line speeds up to 15 km/h.{{/}}

{{r ref=c2 kind=functional}}The analyser shall report a flat longer than 40 mm.{{/}}

{{r ref=c3 kind=functional}}The viewer shall open the newest inspection within two seconds.{{/}}

{{r ref=c4 kind=functional}}The planner shall list the units due this week in order of mileage.{{/}}

{{r ref=c5 kind=functional}}The clear button shall empty the search field.{{/}}

{{r ref=c6 kind=functional}}The system shall use the Common Safety Method for each change.{{/}}

{{r ref=c7 kind=functional}}The system shall record the significant wear limit set for each wheel profile.{{/}}

{{r ref=c8 kind=functional}}The system shall keep at least one copy off site.{{/}}
`),
}
