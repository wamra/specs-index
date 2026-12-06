"""Edit scenarios as operations on the annotated sources."""
R, E = "⟦", "⟧"

def m(s):
    return s.replace("<<", R).replace(">>", E).replace("!!", "¦")

def ops(*items):
    return [tuple([i[0]] + [m(x) for x in i[1:]]) for i in items]

EDITS = {
 "01_nursery_climate_brd": {
  "typo": ops(("replace", "temperature and humidity in every bay", "temperature and humidty in every bay")),
  "reorder": ops(("swap",
    "<<I a8!!GHC-020>>: <<R a8 constraint!!The solution must reuse the existing vent motors; replacing them is not funded.>>",
    "<<I a9!!GHC-021>>: <<R a9 constraint!!All mains wiring must be signed off to <<N!!BS 7671>> before a bay goes live.>>")),
  "insert": ops(("after", "when the broadband line is down.>>\n",
    "\n<<I a11!!GHC-023>>: <<R a11 constraint!!Sensors in the propagation bay must tolerate daily misting.>>\n")),
 },
 "03_dock_scheduling_fds": {
  "typo": ops(("replace", "reads the trailer plate and matches", "reads the trailer plate and macthes")),
  "reorder": ops(("swap",
    "<<I c1!!DKB-FD-01>> — <<R c1 functional!!A haulier can book a door slot in 30-minute steps up to fourteen days ahead.>>\nSatisfies: <<L c1 implements ?NEED-3!!NEED-3>>",
    "<<I c2!!DKB-FD-02>> — <<R c2 functional!!The scheduler allocates only doors whose temperature zone matches the declared load.>>\nSatisfies: <<L c2 implements ?NEED-5!!NEED-5>>")),
  "insert": ops(("after", "Refines: <<L c4 parent_of c5!!DKB-FD-04>>\n",
    "\n<<I c11!!DKB-FD-06>> — <<R c11 functional!!A driver without a booking is given a ticket for the holding bay.>>\nDepends on: <<L c11 depends_on c4!!DKB-FD-04>>\n")),
 },
 "07_bikeshare_mixed_ids": {
  "typo": ops(("replace", "before a ride starts if the battery", "before a ride starts if teh battery")),
  "reorder": ops(("swap",
    "<<I g4!!REQ_APP_07>> – <<R g4 functional!!A rider can unlock a bike by scanning the code on the handlebar.>>",
    "<<I g6!!REQ_APP_9>> – <<R g6 functional!!The app shows the price per minute before the unlock is confirmed.>>")),
  "insert": ops(("after", "<<L g10 traces_to g7!!the flat tyre item>> in the app list.\n",
    "[<<I g13!!OPS.4.4>>] <<R g13 functional!!The back office shall list bikes that have not moved for three days.>>\n")),
 },
 "08_leisure_centre_duplicates": {
  "typo": ops(("replace", "than the lifeguard ratio allows", "than the lifegaurd ratio allows")),
  "reorder": ops(("swap",
    "| <<I h2!!LC-2>> | <<R h2 constraint!!The system shall not accept more bookings per session than the lifeguard ratio allows.>> |",
    "| <<I h3!!LC-3>> | <<R h3 functional!!Parents booking a child’s lesson shall record any medical note the teacher needs.>> |")),
  "insert": ops(("after", "shall switch on only for booked hours.>> |\n",
    "| <<I h11!!LC-9>> | <<R h11 functional!!A squash court booking shall include racket hire as an option.>> |\n")),
 },
 "10_auction_runon_lines": {
  "typo": ops(("replace", "within 300 ms of being placed", "within 300 ms of beign placed")),
  "reorder": ops(("swap",
    "<<I j1!!BID01>> <<R j1 functional!!Bidders must verify a payment card before their first bid.>>",
    "<<I j3!!BID03>> <<R j3 functional!!A bidder under sanction screening hold shall not be able to bid.>>")),
  "insert": ops(("after", "refuse a bid with one key.>>\n",
    "<<I j13!!BID13>> <<R j13 functional!!The rostrum screen shall show the reserve status of the current lot.>>\n")),
 },
 "11_shelter_odd_tables": {
  "typo": ops(("replace", "need to appear on the kennel card", "need to apear on the kennel card")),
  "reorder": ops(("swap",
    "| <<R k5 constraint!!No animal shall be euthanised without two recorded approvals.>> | <<I k5!!TR/07>> | meeting <<N!!12-2025>> |",
    "| <<R k6 constraint!!Adopter addresses must be deleted six years after the last contact.>> | <<I k6!!TR/08>> | <<N!!GDPR Art. 5>> |")),
  "insert": ops(("after", "after fifteen minutes.>> | <<L k8 parent_of k10!!ENV-1>> | pager |\n",
    "| <<I k12!!ENV-5>> | <<R k12 functional!!A door left open for ten minutes shall page the duty keeper.>> |  | contact |\n")),
 },
 "12_marina_lists": {
  "typo": ops(("replace", "metered per berth and billed monthly", "metered per berth and billed montly")),
  "reorder": ops(("swap",
    "<<R m1 functional!!The system shall hold the length, beam and draught limit of every berth.>>",
    "<<R m2 functional!!A vessel shall only be allocated to a berth it physically fits.>>")),
  "insert": ops(("after", "below −2 °C.>>\n",
    "* <<R m12 functional!!Waste pump-out requests are queued in the order received.>>\n")),
 },
}
