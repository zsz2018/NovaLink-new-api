import { createFileRoute, Outlet, redirect } from '@tanstack/react-router'

import { ticketListSearchSchema } from '@/features/support-tickets/lib/tickets'
import { TicketList } from '@/features/support-tickets/ticket-list'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

export const Route = createFileRoute('/_authenticated/admin/support-tickets')({
  validateSearch: ticketListSearchSchema,
  beforeLoad: () => {
    const user = useAuthStore.getState().auth.user
    if (!user || user.role < ROLE.ADMIN) throw redirect({ to: '/403' })
  },
  component: TicketListRoute,
})

function TicketListRoute() {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  return (
    <>
      <TicketList
        view='admin'
        search={search}
        onSearchChange={(nextSearch) =>
          void navigate({ to: '/admin/support-tickets', search: nextSearch })
        }
      />
      <Outlet />
    </>
  )
}
