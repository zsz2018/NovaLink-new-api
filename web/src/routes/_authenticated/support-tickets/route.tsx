import { createFileRoute, Outlet } from '@tanstack/react-router'

import { ticketListSearchSchema } from '@/features/support-tickets/lib/tickets'
import { TicketList } from '@/features/support-tickets/ticket-list'

export const Route = createFileRoute('/_authenticated/support-tickets')({
  validateSearch: ticketListSearchSchema,
  component: TicketListRoute,
})

function TicketListRoute() {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  return (
    <>
      <TicketList
        view='personal'
        search={search}
        onSearchChange={(nextSearch) =>
          void navigate({ to: '/support-tickets', search: nextSearch })
        }
      />
      <Outlet />
    </>
  )
}
