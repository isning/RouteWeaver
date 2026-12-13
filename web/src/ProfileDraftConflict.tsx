export function profileDraftChanged(_error: unknown) {
  return false;
}

export function ProfileDraftConflict(_props: {
  profileID: string;
  onClose: () => void;
}) {
  return null;
}
