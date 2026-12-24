import React, { useCallback, useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { useAuth } from '../hooks/useAuth';
import api from '../services/api';
import MockCheckoutModal from './MockCheckoutModal';

type OfferArtwork = {
  id: string;
  title?: string;
  previewUrl?: string;
  imageUrl?: string;
  marketplace?: { price?: number };
};

type Offer = {
  id: string;
  artworkId: string;
  buyerId: string;
  sellerId: string;
  amount: number;
  license: string;
  message?: string;
  counterAmount?: number;
  counterMessage?: string;
  acceptedAmount?: number;
  status: string;
  expiresAt: string;
  counterpartyUsername?: string;
  artwork: OfferArtwork;
};

const getErrorMessage = (error: unknown) => {
  const requestError = error as { response?: { data?: { error?: string } } };
  return requestError.response?.data?.error || 'Request failed. Please try again.';
};

const Offers = () => {
  const { currentUser, setAuthModal } = useAuth();
  const [direction, setDirection] = useState<'sent' | 'received'>('sent');
  const [offers, setOffers] = useState<Offer[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [actionError, setActionError] = useState('');
  const [counteringId, setCounteringId] = useState('');
  const [counterAmount, setCounterAmount] = useState('');
  const [counterMessage, setCounterMessage] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [checkoutOffer, setCheckoutOffer] = useState<Offer | null>(null);

  const loadOffers = useCallback(async () => {
    if (!currentUser) {
      setOffers([]);
      setLoading(false);
      return;
    }
    setLoading(true);
    setError('');
    try {
      const result = await api.getMyOffers(direction);
      setOffers(Array.isArray(result) ? result : []);
    } catch (requestError) {
      setError(getErrorMessage(requestError));
    } finally {
      setLoading(false);
    }
  }, [currentUser, direction]);

  useEffect(() => {
    loadOffers();
  }, [loadOffers]);

  const respond = async (offer: Offer, action: 'accept' | 'reject' | 'withdraw' | 'accept_counter') => {
    setSubmitting(true);
    setActionError('');
    try {
      await api.respondToOffer(offer.id, { action });
      await loadOffers();
    } catch (requestError) {
      setActionError(getErrorMessage(requestError));
    } finally {
      setSubmitting(false);
    }
  };

  const submitCounter = async (event: React.FormEvent<HTMLFormElement>, offer: Offer) => {
    event.preventDefault();
    const amount = Number(counterAmount);
    if (!Number.isFinite(amount) || amount <= 0) {
      setActionError('Enter a counter amount greater than zero.');
      return;
    }
    setSubmitting(true);
    setActionError('');
    try {
      await api.respondToOffer(offer.id, {
        action: 'counter',
        counterAmount: amount,
        counterMessage,
      });
      setCounteringId('');
      setCounterAmount('');
      setCounterMessage('');
      await loadOffers();
    } catch (requestError) {
      setActionError(getErrorMessage(requestError));
    } finally {
      setSubmitting(false);
    }
  };

  if (!currentUser) {
    return (
      <main className="mx-auto max-w-3xl px-4 py-16 text-center">
        <h1 className="text-2xl font-bold text-gray-900 dark:text-white">Artwork offers</h1>
        <p className="mt-3 text-gray-600 dark:text-gray-300">Sign in to make and manage artwork offers.</p>
        <button
          type="button"
          onClick={() => setAuthModal({ isOpen: true, mode: 'login' })}
          className="mt-5 rounded-lg bg-indigo-600 px-5 py-2 text-white hover:bg-indigo-700"
        >
          Sign in
        </button>
      </main>
    );
  }

  return (
    <main className="mx-auto max-w-5xl px-4 py-8">
      <div className="mb-6 flex flex-wrap items-end justify-between gap-4">
        <div>
          <h1 className="text-3xl font-bold text-gray-900 dark:text-white">Artwork offers</h1>
          <p className="mt-1 text-sm text-gray-600 dark:text-gray-300">
            Negotiate a price before completing the existing mock checkout. No real charges are made.
          </p>
        </div>
        <Link to="/marketplace" className="text-sm font-medium text-indigo-600 hover:underline dark:text-indigo-400">
          Browse marketplace
        </Link>
      </div>

      <div className="mb-5 flex gap-2 border-b border-gray-200 dark:border-gray-700">
        {(['sent', 'received'] as const).map((tab) => (
          <button
            key={tab}
            type="button"
            onClick={() => {
              setDirection(tab);
              setActionError('');
            }}
            className={`border-b-2 px-4 py-3 text-sm font-medium capitalize ${
              direction === tab
                ? 'border-indigo-600 text-indigo-600 dark:text-indigo-400'
                : 'border-transparent text-gray-500 hover:text-gray-800 dark:text-gray-400 dark:hover:text-white'
            }`}
          >
            {tab} offers
          </button>
        ))}
      </div>

      {actionError && (
        <p role="alert" className="mb-4 rounded-lg bg-red-50 p-3 text-sm text-red-700 dark:bg-red-950/30 dark:text-red-300">
          {actionError}
        </p>
      )}
      {error && (
        <p role="alert" className="mb-4 rounded-lg bg-red-50 p-3 text-sm text-red-700 dark:bg-red-950/30 dark:text-red-300">
          {error}
          <button type="button" onClick={loadOffers} className="ml-2 underline">Retry</button>
        </p>
      )}
      {loading ? (
        <div className="py-16 text-center text-gray-500">Loading offers…</div>
      ) : offers.length === 0 ? (
        <div className="rounded-xl bg-white p-8 text-center text-gray-600 shadow-sm dark:bg-gray-800 dark:text-gray-300">
          No {direction} offers yet.
        </div>
      ) : (
        <div className="space-y-4">
          {offers.map((offer) => {
            const expired = Date.parse(offer.expiresAt) <= Date.now();
            const image = offer.artwork?.previewUrl || offer.artwork?.imageUrl;
            const countering = counteringId === offer.id;
            return (
              <article key={offer.id} className="rounded-xl bg-white p-5 shadow-sm dark:bg-gray-800">
                <div className="flex flex-col gap-4 sm:flex-row">
                  {image && (
                    <img src={image} alt="" className="h-24 w-full rounded-lg object-cover sm:w-32" />
                  )}
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <h2 className="text-lg font-semibold text-gray-900 dark:text-white">
                        {offer.artwork?.title || 'Artwork'}
                      </h2>
                      <span className="rounded-full bg-gray-100 px-3 py-1 text-xs font-medium capitalize text-gray-700 dark:bg-gray-700 dark:text-gray-200">
                        {expired && (offer.status === 'pending' || offer.status === 'countered' || offer.status === 'accepted')
                          ? `${offer.status} · expired`
                          : offer.status}
                      </span>
                    </div>
                    <p className="mt-1 text-sm capitalize text-gray-500 dark:text-gray-400">
                      {direction === 'sent' ? 'Seller' : 'Buyer'}: {offer.counterpartyUsername || 'User'} · {offer.license} license
                    </p>
                    <p className="mt-3 text-sm text-gray-700 dark:text-gray-200">
                      Your offer: <strong>${Number(offer.amount).toFixed(2)}</strong>
                      {offer.counterAmount > 0 && (
                        <> · Counter: <strong>${Number(offer.counterAmount).toFixed(2)}</strong></>
                      )}
                      {offer.acceptedAmount > 0 && (
                        <> · Agreed: <strong>${Number(offer.acceptedAmount).toFixed(2)}</strong></>
                      )}
                    </p>
                    {offer.message && <p className="mt-2 text-sm text-gray-600 dark:text-gray-300">{offer.message}</p>}
                    {offer.counterMessage && (
                      <p className="mt-1 text-sm text-gray-600 dark:text-gray-300">Seller: {offer.counterMessage}</p>
                    )}
                    {offer.status === 'accepted' && direction === 'sent' && !expired && (
                      <button
                        type="button"
                        onClick={() => setCheckoutOffer(offer)}
                        className="mt-4 rounded-lg bg-indigo-600 px-4 py-2 text-sm font-medium text-white hover:bg-indigo-700"
                      >
                        Checkout at agreed price
                      </button>
                    )}

                    {!expired && direction === 'received' && offer.status === 'pending' && (
                      <div className="mt-4 flex flex-wrap gap-2">
                        <button type="button" disabled={submitting} onClick={() => respond(offer, 'accept')} className="rounded-lg bg-green-600 px-3 py-2 text-sm text-white disabled:opacity-50">Accept</button>
                        <button type="button" disabled={submitting} onClick={() => respond(offer, 'reject')} className="rounded-lg border border-gray-300 px-3 py-2 text-sm text-gray-700 dark:border-gray-600 dark:text-gray-200 disabled:opacity-50">Reject</button>
                        <button
                          type="button"
                          disabled={submitting}
                          onClick={() => {
                            setCounteringId(countering ? '' : offer.id);
                            setCounterAmount(String(Number(offer.amount).toFixed(2)));
                            setCounterMessage('');
                          }}
                          className="rounded-lg border border-indigo-600 px-3 py-2 text-sm text-indigo-700 dark:text-indigo-300 disabled:opacity-50"
                        >
                          Counter
                        </button>
                      </div>
                    )}
                    {!expired && direction === 'sent' && offer.status === 'countered' && (
                      <div className="mt-4 flex flex-wrap gap-2">
                        <button type="button" disabled={submitting} onClick={() => respond(offer, 'accept_counter')} className="rounded-lg bg-green-600 px-3 py-2 text-sm text-white disabled:opacity-50">Accept counter</button>
                        <button type="button" disabled={submitting} onClick={() => respond(offer, 'withdraw')} className="rounded-lg border border-gray-300 px-3 py-2 text-sm text-gray-700 dark:border-gray-600 dark:text-gray-200 disabled:opacity-50">Withdraw</button>
                      </div>
                    )}
                    {!expired && direction === 'sent' && offer.status === 'pending' && (
                      <button type="button" disabled={submitting} onClick={() => respond(offer, 'withdraw')} className="mt-4 rounded-lg border border-gray-300 px-3 py-2 text-sm text-gray-700 dark:border-gray-600 dark:text-gray-200 disabled:opacity-50">
                        Withdraw offer
                      </button>
                    )}
                    {countering && (
                      <form onSubmit={(event) => submitCounter(event, offer)} className="mt-4 max-w-md space-y-3 rounded-lg border border-gray-200 p-4 dark:border-gray-700">
                        <label className="block text-sm font-medium text-gray-700 dark:text-gray-200">
                          Counter amount
                          <input
                            type="number"
                            min="0.01"
                            max={offer.artwork?.marketplace?.price}
                            step="0.01"
                            required
                            value={counterAmount}
                            onChange={(event) => setCounterAmount(event.target.value)}
                            className="mt-1 w-full rounded-lg border border-gray-300 px-3 py-2 dark:border-gray-600 dark:bg-gray-700 dark:text-white"
                          />
                        </label>
                        <label className="block text-sm font-medium text-gray-700 dark:text-gray-200">
                          Message (optional)
                          <textarea
                            rows={2}
                            maxLength={500}
                            value={counterMessage}
                            onChange={(event) => setCounterMessage(event.target.value)}
                            className="mt-1 w-full rounded-lg border border-gray-300 px-3 py-2 dark:border-gray-600 dark:bg-gray-700 dark:text-white"
                          />
                        </label>
                        <div className="flex gap-2">
                          <button type="submit" disabled={submitting} className="rounded-lg bg-indigo-600 px-3 py-2 text-sm text-white disabled:opacity-50">
                            {submitting ? 'Sending…' : 'Send counter'}
                          </button>
                          <button type="button" onClick={() => setCounteringId('')} className="rounded-lg px-3 py-2 text-sm text-gray-600 dark:text-gray-300">Cancel</button>
                        </div>
                      </form>
                    )}
                  </div>
                </div>
              </article>
            );
          })}
        </div>
      )}

      {checkoutOffer && (
        <MockCheckoutModal
          artwork={{
            ...checkoutOffer.artwork,
            marketplace: {
              ...checkoutOffer.artwork?.marketplace,
              price: checkoutOffer.acceptedAmount || 0,
            },
          }}
          license={checkoutOffer.license}
          offerId={checkoutOffer.id}
          onClose={() => setCheckoutOffer(null)}
          onSuccess={() => {
            setCheckoutOffer(null);
            loadOffers();
          }}
        />
      )}
    </main>
  );
};

export default Offers;
