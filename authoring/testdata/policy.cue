package policy

#Wait: {
    receive: "review.answer"
    withinMinutes: *30 | (int & >0)
    on: expired: string
}
