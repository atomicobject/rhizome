export const stats = (over = {}) => ({
  members: 0,
  byKind: {},
  byConfidence: {},
  perMonth: [],
  openRisks: 0,
  decisions: 0,
  restricted: 0,
  newSince: 0,
  changedCitations: 0,
  newSources: 0,
  ...over,
});
