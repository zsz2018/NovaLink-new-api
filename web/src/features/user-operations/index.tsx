import { useTranslation } from 'react-i18next'

import {
  sideDrawerContentClassName,
  sideDrawerFormClassName,
  sideDrawerHeaderClassName,
} from '@/components/drawer-layout'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { ReferralRecords } from '@/features/referrals/components/referral-records'

import { CollectionRunsPanel } from './components/collection-runs-panel'
import { ConfigPanel } from './components/config-panel'
import { OverviewPanel } from './components/overview-panel'
import { ProfilesPanel } from './components/profiles-panel'
import { RewardsPanel } from './components/rewards-panel'

export default function UserOperationsDrawer(props: {
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const { t } = useTranslation()
  return (
    <Sheet open={props.open} onOpenChange={props.onOpenChange}>
      <SheetContent
        side='right'
        className={sideDrawerContentClassName(
          '@container/operations sm:max-w-[min(96vw,1800px)]'
        )}
      >
        <Tabs defaultValue='overview' className='min-h-0 min-w-0 flex-1 gap-0'>
          <SheetHeader
            className={sideDrawerHeaderClassName(
              'min-w-0 shrink-0 flex-col gap-3 pr-12 sm:pr-14 @min-[64rem]/operations:flex-row @min-[64rem]/operations:items-center @min-[64rem]/operations:gap-6'
            )}
          >
            <div className='min-w-0 space-y-0.5 @min-[64rem]/operations:w-[clamp(20rem,28cqw,26rem)] @min-[64rem]/operations:shrink-0'>
              <SheetTitle>{t('User operations overview')}</SheetTitle>
              <SheetDescription>
                {t(
                  'Monitor user activity, manage user levels, earnings and campaign rewards'
                )}
              </SheetDescription>
            </div>
            <div className='flex w-full max-w-full min-w-0 items-center overflow-x-auto overflow-y-hidden p-1 @min-[64rem]/operations:w-auto'>
              <TabsList
                aria-label={t('User operations sections')}
                className='shrink-0'
              >
                <TabsTrigger value='overview'>{t('Overview')}</TabsTrigger>
                <TabsTrigger value='config'>
                  {t('User levels and reward rules')}
                </TabsTrigger>
                <TabsTrigger value='profiles'>
                  {t('User levels and earnings')}
                </TabsTrigger>
                <TabsTrigger value='rewards'>{t('Reward records')}</TabsTrigger>
                <TabsTrigger value='referral'>
                  {t('Referral earnings and withdrawals')}
                </TabsTrigger>
                <TabsTrigger value='collection-runs'>
                  {t('Collection status')}
                </TabsTrigger>
              </TabsList>
            </div>
          </SheetHeader>
          <TabsContent
            value='overview'
            className={sideDrawerFormClassName('min-w-0')}
          >
            <OverviewPanel />
          </TabsContent>
          <TabsContent
            value='config'
            className={sideDrawerFormClassName('min-w-0 pt-0 sm:pt-0')}
          >
            <ConfigPanel />
          </TabsContent>
          <TabsContent
            value='profiles'
            className={sideDrawerFormClassName('min-w-0 gap-2 py-2 sm:py-2')}
          >
            <ProfilesPanel />
          </TabsContent>
          <TabsContent
            value='rewards'
            className={sideDrawerFormClassName('min-w-0')}
          >
            <RewardsPanel />
          </TabsContent>
          <TabsContent
            value='referral'
            className={sideDrawerFormClassName('min-w-0')}
          >
            <ReferralRecords admin />
          </TabsContent>
          <TabsContent
            value='collection-runs'
            className={sideDrawerFormClassName('min-w-0')}
          >
            <CollectionRunsPanel />
          </TabsContent>
        </Tabs>
      </SheetContent>
    </Sheet>
  )
}
