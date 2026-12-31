property "reply" { answer_of = "review" }

waits {
  receive = "review.answer"
  on "answered" { to = "checkRevision" }
  on "expired" { to = "escalate" }

  wait "review" {}
  wait "retry" { within_minutes = 5 }
}

step "checkRevision" { read = "reply" }
step "escalate" {}
