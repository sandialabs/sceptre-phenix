# VNC recordings of minimega

Small recordings that the recorder of minimega made, for the tests of the
recording player. `fixtures_test.go` runs the recorder against a small RFB
server.

| File            | Recorder                                | Holds                                                                                             |
| --------------- | --------------------------------------- | ------------------------------------------------------------------------------------------------- |
| `3.4.0.fb`      | minimega 3.4.0                          | full frames, a chunk border in a header, a Bell, a ServerCutText, two size changes, a cut message |
| `3.6.0.fb`      | sandia-minimega/minimega#1901 (3.6.0)   | partial rectangles, a size change, a size change in a pause, the stop marker                      |
| `3.6.0-full.fb` | sandia-minimega/minimega#1901 (3.6.0)   | a recording that reached its size limit, so it has no stop marker                                 |
| `*.kb`          | the same as the `.fb` file of that name | typed text, a click, Ctrl+Alt+Del, Win+R, and in `3.6.0.kb` a pause with Shift down               |

To make them again, run `make.sh <checkout>` with a minimega checkout that has
the 3.6.0 recorder and the tag `3.4.0`. It needs Docker, and it does not change
the checkout.
