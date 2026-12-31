#Wait: {
    receive: string
    withinMinutes: *30 | (int & >0)
    on: {
        answered: string
        expired: string
        withdrawn?: string
    }
}

properties: reply: answerOf: "review"
steps: {
    review: #Wait & {
        receive: "review.answer"
        on: answered: "checkRevision"
        on: expired: "escalate"
    }
    retry: review & {withinMinutes: 5}
    checkRevision: {read: "reply"}
    escalate: {}
}
