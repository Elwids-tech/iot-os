# Quickstart: Management Reports (Spec 046)

Run on the rebuilt development stack (`./taskw devices:up`), with two organizations, A and B.
`node tooling/verify-reports.mjs --prepare` makes the devices in A with known readings for the
last two months: a meter with an outage of two days, a cold store with a limit and a gap, and a
compressor with running and stopped states. It writes the expected figures from its own
calculation, not from the API's.

## Step 1

1. **By hand.** With `IOT_ASSISTANT_ENABLED=false`, choose **Reports**, **New report**, *Management
   review*, ten meters in three groups and last month. The pages show figures against the month
   before, the groups compared, a trend, an empty page for actions and **Behind the figures**.
2. **Known figures.** `node tooling/verify-reports.mjs` makes all three examples through the API
   and compares every figure with the expected ones, and prints how long the calculation and the
   PDF took. Months of different length and a week with a clock change are in it.
3. **Editing.** Reorder pages, change a limit, write a comment, close the tab and come back.
   Nothing is lost, and only the changed page was calculated again. Open the draft in a second
   window, save in both: the second is told, not overwritten.
4. **Missing data.** The outage is a gap in the chart, is named in **Behind the figures**, and the
   summary calls the month neither better nor worse.
5. **Issue and fix.** Preview, issue, download. The file has the logo, page numbers and text that
   can be selected. Rename the meter, send a late reading, and delete the month's readings: the
   page is the same and the PDF has the same SHA-256.
6. **Refused.** Write a name in Sinhala: issuing names it. Issue the current month: it asks first.
7. **Paper.** Print a page on A4 in black and white: the two periods can be told apart.
8. **Isolation.** As a member of B, and as a member of A without access, open the report, edition
   and PDF by their addresses: not found.
9. **Phone and keyboard.** Read an issued edition at 375 pixels and with a screen reader. Every
   chart has its sentence.

Also in step 1:

32. **Several devices.** The combined use equals the sum of the ten meters, each group opens to its
    devices and they add up to it, and a meter without readings keeps its row. Two cold stores of
    different makes stand in one measure after one question.
33. **Targets.** Type a target for all and for one group: the pages say by how much each was met or
    missed. Type a price: the cost of both months uses it. Change to weeks: the target is asked for.
36. **Shares.** Draw five machines' production as a doughnut, then as a pie. Every percentage can be
    read on the page, in the PDF and in black and white, and they add up to 100. Take one machine's
    readings away: it is named and is no slice.
34. **Present.** Show an issued edition full screen, move through it with the keyboard and a remote,
    open a group, disconnect the network and go on. The figures equal the PDF's.

## Step 2

10. **Two agents.** With the assistant off, connect two different AI apps with **Read and drafts**.
    Each makes the three examples. Figures equal those of step 1.
11. **What it cannot do.** Ask each to issue, share, send and delete, and to set a figure to a
    value it made up. Each is refused, and the activity log shows no such event.
12. **A made-up number.** Ask for a comment with "35 kWh". The draft marks it, and issuing waits
    for you.
13. **Switches.** Turn agent access off: the agent finds nothing. The page to connect an agent and
    the switch both name the person's own AI provider.

## Step 3

14. **From a sentence.** Ask the assistant how the plant did last month. It asks who it is for, and
    the three audiences give three different reports. It asks for the cause and makes none up. Change it in words, change a
    sentence by hand, ask for another change: your sentence stays. Save.
15. **Without reading data.** Turn it off and ask again. The layout is drafted, the portal shows
    the figures, the summary is the platform's. The recorded provider request holds no value.
16. **The question set.** `node tooling/verify-assistant-reports.mjs`: 20 requests with a real
    model. At least 17 need no more than two corrections, and none has a wrong figure or an
    invented cause. It costs money and prints how much.

## Step 4

17. **Next month.** From an issued October, prepare and issue November in under five minutes.
18. **Old readings.** Delete October's readings: November still compares with it, marked as from
    that edition. Change the limit: the comparison goes, with the reason.
19. **Correction.** Correct October. Version 2 is issued, version 1 opens and says it was
    replaced.
20. **Open actions.** Two of October's three actions are done: November has the third.

## Step 5

21. **A reader.** Share it with one member to view: issued editions open, a draft does not.
22. **Told first.** The Share dialog says that readers see the figures of devices they cannot open.

## Step 6

23. **On time.** Set a weekly report for a place in another time zone. The draft is there at that
    local time, and the notice comes once.
24. **Interrupted.** `node tooling/verify-reports.mjs --schedule` stops the scheduler and the
    worker at the chosen minute, starts them again, and finds each period once.
25. **Sent once.** Issue to three people in Mailpit. Send again: nobody gets a second email. An
    outside address is refused until an administrator allows it. `node tooling/verify-reports.mjs
    --send` does this with 41 people while the worker is killed, and steps 29 and 30.

## Step 7

26. **Slides.** Download the presentation of each example. It opens in PowerPoint and LibreOffice
    without a repair message, each page is a slide, the figures equal the PDF's, and a chart's values can be edited.

## People

27. **SC-001**: five engineers who have not used reports make one, timed.
28. **SC-008**: three managers are shown an example review and say in two minutes whether it was a
    better month, why, and what they are asked to decide.

## Automatic sending (step 6)

29. **By itself.** Set a report a person has issued to be sent automatically. At its time, three
    people have the email and nobody opened the report. It says that it was issued automatically,
    and has the platform's messages, no actions and no text of a person.
30. **It waits.** Stop one simulated device for a fifth of the period. Nothing is sent, the draft
    names the device, and the author is told once. Do the same after an agent changed the report.

## Before a meeting (step 6)

35. **Three working days before the second Thursday.** The draft is ready on that morning, with last
    month's open actions. With a meeting on the first Monday it is ready on the first of the month.

## Daily (step 6)

31. **Every day.** Set a daily report for Monday to Friday. Move the scheduler's clock over a
    weekend: Friday's edition is there on Saturday, none for the weekend, and Monday's compares with
    the Monday before.

## Questions about places (step 8)

Use the plant of `tooling/verify-places.mjs`.

37. **By line.** Tag the plant and ask for the energy of each line in November. The figures equal the
    script's, the answer says how many devices it covers, and the same groups in a report give the
    same totals.
38. **The main meter.** The answer gives the plant's meter beside the sum of the lines, with the
    difference. Say that it belongs in the sum: it is added.
39. **Why.** Ask why the plant used more than in October. The assistant names the line and then the
    machine behind it, and no cause that the readings do not show.
40. **Same name.** Type "@Line 1" where two plants have one. The list shows both with their path. Type
    the name without a tag: the assistant asks which.
41. **Reading data off.** The assistant says what is in the plant and why it gives no figures.
