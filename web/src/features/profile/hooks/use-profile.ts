/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import i18next from 'i18next'
import { useState, useEffect, useCallback, useRef } from 'react'
import { toast } from 'sonner'

import { handleServerError } from '@/lib/handle-server-error'

import { getUserProfile, updateUserProfile, updateUserSettings } from '../api'
import type {
  UserProfile,
  UpdateUserRequest,
  UpdateUserSettingsRequest,
} from '../types'

// ============================================================================
// Profile Hook
// ============================================================================

export function useProfile() {
  const [profile, setProfile] = useState<UserProfile | null>(null)
  const [loading, setLoading] = useState(true)
  const [updating, setUpdating] = useState(false)

  const profileRequest = useRef<symbol | null>(null)
  const loadProfile = useCallback((silent: boolean) => {
    const request = Symbol()
    profileRequest.current = request
    return getUserProfile()
      .then((response) => {
        if (request !== profileRequest.current) return
        if (response.success && response.data) {
          setProfile(response.data)
        } else if (!silent) {
          handleServerError(response, i18next.t('Failed to load profile'))
        }
      })
      .catch((error) => {
        if (!silent && request === profileRequest.current) {
          handleServerError(error, i18next.t('Failed to load profile'))
        }
      })
      .finally(() => {
        if (request === profileRequest.current) setLoading(false)
      })
  }, [])

  useEffect(() => {
    void loadProfile(false)
    return () => {
      profileRequest.current = null
    }
  }, [loadProfile])

  const fetchProfile = useCallback(
    (silent = false) => {
      if (!silent) setLoading(true)
      return loadProfile(silent)
    },
    [loadProfile]
  )

  const refreshProfile = useCallback(() => loadProfile(true), [loadProfile])

  // Update user profile
  const updateProfile = useCallback(
    async (data: UpdateUserRequest): Promise<boolean> => {
      try {
        setUpdating(true)
        const response = await updateUserProfile(data)

        if (response.success) {
          toast.success(i18next.t('Profile updated successfully'))
          await refreshProfile() // Refresh profile silently
          return true
        }

        handleServerError(response, i18next.t('Failed to update profile'))
        return false
      } catch (error) {
        handleServerError(error, i18next.t('Failed to update profile'))
        return false
      } finally {
        setUpdating(false)
      }
    },
    [refreshProfile]
  )

  // Update user settings
  const updateSettings = useCallback(
    async (data: UpdateUserSettingsRequest): Promise<boolean> => {
      try {
        setUpdating(true)
        const response = await updateUserSettings(data)

        if (response.success) {
          toast.success(i18next.t('Settings updated successfully'))
          await refreshProfile() // Refresh profile silently
          return true
        }

        handleServerError(response, i18next.t('Failed to update settings'))
        return false
      } catch (error) {
        handleServerError(error, i18next.t('Failed to update settings'))
        return false
      } finally {
        setUpdating(false)
      }
    },
    [refreshProfile]
  )

  return {
    profile,
    loading,
    updating,
    fetchProfile,
    refreshProfile,
    updateProfile,
    updateSettings,
  }
}
