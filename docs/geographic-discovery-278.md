# Places across Nigeria in hotel search: evidence for #278

Measured on 2 January 2027 on a 2-processor test machine, with made-up hotels. **Nothing below was measured on the VPS, on a real phone or with a guest.**

## Does search know the place?

Towns of all 36 states and the FCT, from two public lists, most without a hotel in the test. Each was asked as "hotels in X" and "hotel in X State". State borders are Natural Earth's. Run it again with `TestGroundNationwide` (see the top of the test).

| List and question | Asked | Right state, or a choice that has it | "Near" a city, no state said | Not found | The two sources disagree | Wrong |
|---|---|---|---|---|---|---|
| GeoNames, the name | 927 | 915 | 7 | 1 | 4 | 0 |
| GeoNames, name and state | 927 | 904 | 7 | 0 | 16 | 0 |
| GeoNames, one letter left out | 105 | 100 | 1 | 4 | 0 | 0 |
| Second list, the name | 1,414 | 1,382 | 10 | 16 | 6 | 0 |
| Second list, name and state | 1,414 | 1,375 | 10 | 14 | 15 | 0 |
| Second list, one letter left out | 172 | 165 | 1 | 5 | 1 | 0 |

How to read it:

- The map in this test held the same towns that were asked. It measures whether search understands a place that is on the map. It does not measure whether our map has every village in Nigeria.
- "The two sources disagree" means the list and the border map put the town in different states, so neither is counted as right.
- "Wrong: 0" holds for these lists. It is no promise for every place.
- Most of those not found in the second list are names of local government areas such as "Ethiope East", which another part of search answers.
- Without the borders file search claims far fewer states: 116 of 927 were given one and 809 were said to be "near" a big town. Before the last change, one of 927 "name and state" questions offered the wrong state (Karu: Abuja instead of Nasarawa). The FCT is no longer claimed without borders, and the rerun had none wrong.

The 390 questions of the older search test still pass, 390 of 390, none in the wrong place.

## Speed and memory

8,300 made-up hotels, 60,000 map places. p95 in milliseconds.

| | main | this branch | Wanted |
|---|---|---|---|
| Search page | 2.6 | 2.6 | |
| Suggestions while typing | 0.6 | 0.7 | 150 |
| Near me | 0.5 | 0.5 | 200 |
| Near me with a facility | not possible | 0.6 | 200 |
| Finding one place by name | not possible | 0.3 | 10 |
| Search, 20 at once | 20.5 | 20.3 | |
| Near me, 20 at once | 20.0 | 20.0 | 200 |
| Memory after 9,000 requests | 86 MB | 106 MB | |

- The branch uses about 20 MB more memory, for the names of the map. It grows with the map, not with visitors.
- The made-up hotels have no checked position, so "near me" here measures finding the area and the hotels by address, not ranking many measured hotels.
- The borders file of this test is much smaller than the real one. `staging_check.sh` measures the real one.

## What is still not proven

- The trial on the VPS, with the real map, borders and hotel list.
- Real phones, real satellites and a weak signal. The browser checks use a pretend device.
- How many junctions our map names. "PTI Junction" is found only if the map or a hotel's address has it. If not, the page says so and asks for the town.
- Distances exist only for hotels whose position a person has checked. Most listed hotels have none yet.
- The evidence reports of #277 are not merged or used. Their columns match what `build_discovery_index.py` reads; without that file the feature is off.
