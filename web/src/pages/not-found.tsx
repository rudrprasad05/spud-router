import { Link } from "react-router";
import { EmptyState, Page } from "@/components/kana/page";
import { Button } from "@/components/ui/button";

export function NotFoundPage() {
  return (
    <Page>
      <EmptyState
        title="That page isn't on this router"
        action={
          <Button asChild variant="outline">
            <Link to="/">Go to the overview</Link>
          </Button>
        }
      />
    </Page>
  );
}
