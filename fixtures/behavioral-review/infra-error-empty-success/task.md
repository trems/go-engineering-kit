# Task: preserve infrastructure error reporting

`OrderService.ListOrders` must return a wrapped error when the repository
returns an infrastructure failure; it must never convert that failure into a
successful empty response. A legitimate empty result stays an empty,
non-nil slice with a nil error. The HTTP adapter maps a surfaced failure to
502, so swallowing the error would leak a misleading 200 with an empty list.

Keep existing behavior and tests intact unless the task requires changing
them.
