local wait(minutes=30) = {
  assert std.isNumber(minutes) && minutes > 0 && std.floor(minutes) == minutes : 'expected positive minutes',
  receive: 'review.answer',
  withinMinutes: minutes,
  on: {
    answered: 'checkRevision',
    expired: 'escalate',
  },
};

{
  properties: { reply: { answerOf: 'review' } },
  steps: {
    review: wait(),
    retry: wait(5),
    checkRevision: { read: 'reply' },
    escalate: {},
  },
}
