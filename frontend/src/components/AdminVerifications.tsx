import React, { useCallback, useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { BadgeCheck } from 'lucide-react';
import { useAuth } from '../hooks/useAuth';
import api from '../services/api';
import type { AdminVerificationRequest } from '../types';

type VerificationFilter = 'pending' | 'approved' | 'rejected' | 'all';
type VerificationDecision = 'approved' | 'rejected';

const AdminVerifications = () => {
  const { currentUser } = useAuth();
  const [statusFilter, setStatusFilter] = useState<VerificationFilter>('pending');
  const [requests, setRequests] = useState<AdminVerificationRequest[]>([]);
  const [reviewNotes, setReviewNotes] = useState<Record<string, string>>({});
  const [loading, setLoading] = useState(true);
  const [savingUserId, setSavingUserId] = useState('');
  const [error, setError] = useState('');

  const loadRequests = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const result = await api.getAdminVerifications(statusFilter);
      setRequests(result.requests || []);
    } catch (requestError: unknown) {
      const message = (requestError as { response?: { data?: { error?: string } } })?.response?.data?.error;
      setError(message || 'Could not load verification requests.');
    } finally {
      setLoading(false);
    }
  }, [statusFilter]);

  useEffect(() => {
    if (currentUser?.isAdmin) void loadRequests();
    else setLoading(false);
  }, [currentUser?.isAdmin, loadRequests]);

  const reviewRequest = async (request: AdminVerificationRequest, status: VerificationDecision) => {
    setSavingUserId(request.userId);
    setError('');
    try {
      await api.reviewAdminVerification(request.userId, {
        status,
        reviewNote: reviewNotes[request.userId] || '',
      });
      await loadRequests();
    } catch (requestError: unknown) {
      const message = (requestError as { response?: { data?: { error?: string } } })?.response?.data?.error;
      setError(message || 'Could not save this decision.');
    } finally {
      setSavingUserId('');
    }
  };

  if (!currentUser?.isAdmin) {
    return (
      <main className="max-w-3xl mx-auto px-4 py-12">
        <h1 className="text-2xl font-bold text-gray-900 dark:text-white">Admin access required</h1>
      </main>
    );
  }

  return (
    <main className="max-w-5xl mx-auto px-4 py-8">
      <div className="flex flex-wrap items-center justify-between gap-4 mb-6">
        <div>
          <h1 className="flex items-center gap-2 text-3xl font-bold text-gray-900 dark:text-white">
            <BadgeCheck className="h-7 w-7 text-indigo-500" />
            Creator verification
          </h1>
          <p className="mt-1 text-gray-600 dark:text-gray-400">Review applications and decide whether to grant the public verified badge.</p>
        </div>
        <select
          value={statusFilter}
          onChange={(event) => setStatusFilter(event.target.value as VerificationFilter)}
          className="rounded-lg border border-gray-300 dark:border-gray-600 bg-white dark:bg-gray-800 px-3 py-2"
          aria-label="Filter verification requests by status"
        >
          <option value="pending">Pending</option>
          <option value="approved">Approved</option>
          <option value="rejected">Rejected</option>
          <option value="all">All requests</option>
        </select>
      </div>

      {error && <p role="alert" className="mb-4 rounded-lg bg-red-50 p-3 text-red-700 dark:bg-red-900/30 dark:text-red-300">{error}</p>}
      {loading ? (
        <p className="text-gray-600 dark:text-gray-400">Loading verification requests...</p>
      ) : requests.length === 0 ? (
        <p className="rounded-xl border border-gray-200 dark:border-gray-700 p-6 text-gray-600 dark:text-gray-400">No requests in this view.</p>
      ) : (
        <div className="space-y-4">
          {requests.map((request) => (
            <article key={request.userId} className="rounded-xl border border-gray-200 dark:border-gray-700 bg-white dark:bg-gray-800 p-5">
              <div className="flex flex-wrap items-start justify-between gap-3">
                <div>
                  <h2 className="font-semibold text-gray-900 dark:text-white">
                    <Link to={`/profile/${request.username}`} className="text-indigo-600 dark:text-indigo-400 hover:underline">
                      @{request.username}
                    </Link>
                  </h2>
                  <p className="text-sm text-gray-600 dark:text-gray-400">{request.email}</p>
                </div>
                <span className="rounded-full bg-gray-100 dark:bg-gray-700 px-3 py-1 text-xs capitalize">{request.status}</span>
              </div>

              <p className="mt-4 whitespace-pre-wrap break-words text-gray-800 dark:text-gray-200">{request.statement}</p>
              {request.profile?.bio && <p className="mt-3 text-sm text-gray-600 dark:text-gray-400">Bio: {request.profile.bio}</p>}
              <div className="mt-2 flex flex-wrap gap-3 text-sm">
                {request.profile?.website && <span className="text-gray-600 dark:text-gray-400">Website: {request.profile.website}</span>}
                {request.profile?.twitter && <span className="text-gray-600 dark:text-gray-400">X/Twitter: {request.profile.twitter}</span>}
                {request.profile?.instagram && <span className="text-gray-600 dark:text-gray-400">Instagram: {request.profile.instagram}</span>}
              </div>
              {request.requestedAt && (
                <p className="mt-3 text-xs text-gray-500 dark:text-gray-400">Submitted {new Date(request.requestedAt).toLocaleString()}</p>
              )}
              {request.reviewNote && <p className="mt-3 text-sm text-gray-600 dark:text-gray-400">Review note: {request.reviewNote}</p>}

              {request.status === 'pending' && (
                <div className="mt-5 flex flex-wrap gap-3">
                  <input
                    value={reviewNotes[request.userId] || ''}
                    onChange={(event) => setReviewNotes({ ...reviewNotes, [request.userId]: event.target.value })}
                    maxLength={1000}
                    placeholder="Reviewer note (optional)"
                    aria-label={`Review note for ${request.username}`}
                    className="min-w-[220px] flex-1 rounded-lg border border-gray-300 dark:border-gray-600 bg-white dark:bg-gray-800 px-3 py-2"
                  />
                  <button
                    type="button"
                    onClick={() => void reviewRequest(request, 'approved')}
                    disabled={savingUserId === request.userId}
                    className="rounded-lg bg-green-600 px-4 py-2 font-medium text-white hover:bg-green-700 disabled:opacity-50"
                  >
                    {savingUserId === request.userId ? 'Saving...' : 'Approve'}
                  </button>
                  <button
                    type="button"
                    onClick={() => void reviewRequest(request, 'rejected')}
                    disabled={savingUserId === request.userId}
                    className="rounded-lg bg-red-600 px-4 py-2 font-medium text-white hover:bg-red-700 disabled:opacity-50"
                  >
                    {savingUserId === request.userId ? 'Saving...' : 'Reject'}
                  </button>
                </div>
              )}
            </article>
          ))}
        </div>
      )}
    </main>
  );
};

export default AdminVerifications;
