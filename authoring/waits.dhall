let wait =
      λ(minutes : Natural) →
        { receive = "review.answer"
        , withinMinutes = minutes
        , on =
          { answered = "checkRevision"
          , expired = "escalate"
          }
        }

let defaultMinutes = 30

in  { properties.reply.answerOf = "review"
    , steps =
      { review = wait defaultMinutes
      , retry = wait 5
      , checkRevision.read = "reply"
      , escalate = {=}
      }
    }
