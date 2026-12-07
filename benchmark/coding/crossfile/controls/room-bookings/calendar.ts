import { overlaps } from './interval';

export type Booking = { room: string; start: number; end: number; status: 'active' | 'cancelled' };

export function canBook(bookings: readonly Booking[], room: string, start: number, end: number): boolean {
  return start < end && !bookings.some(booking =>
    booking.room === room && booking.status === 'active' && overlaps(start, end, booking.start, booking.end));
}
